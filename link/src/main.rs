use std::{
    collections::HashMap,
    io::BufRead,
    net::{Ipv4Addr, SocketAddr},
    os::unix::fs::OpenOptionsExt,
    path::{Path, PathBuf},
    sync::Arc,
    time::Duration,
};

use anyhow::{Context, Result, bail};
use iroh::{
    Endpoint, EndpointAddr, EndpointId, RelayConfig, RelayMap, RelayMode, RelayUrl, SecretKey,
    address_lookup::{AddressLookup, EndpointData, Error as LookupError, Item},
    dns::{DnsResolver, FallbackMode},
    endpoint::{
        Connection, Incoming, PortmapperConfig, QuicTransportConfig, RecvStream, SendStream,
        presets,
    },
    tls::CaTlsConfig,
};
use iroh_mdns_address_lookup::MdnsAddressLookup;
use n0_future::{StreamExt, boxed::BoxStream};
use percent_encoding::percent_decode_str;
use tokio::{
    io::{AsyncBufReadExt, AsyncWriteExt, BufReader, copy, copy_buf},
    net::{UnixListener, UnixStream},
    sync::{Mutex, Semaphore},
    time::{sleep, timeout},
};
use url::Url;
use webpki_root_certs::TLS_SERVER_ROOT_CERTS;

const PROTOCOL: &[u8] = b"agent-session/1";
const CONNECT_LIMIT: Duration = Duration::from_secs(15);
const HANDSHAKE_LIMIT: Duration = Duration::from_secs(10);
const STREAM_LIMIT: Duration = Duration::from_secs(30);
const STRANGER_LIMIT: Duration = Duration::from_secs(10);
const ACCEPT_PAUSE: Duration = Duration::from_millis(100);

const HANDSHAKES: usize = 32;
const STRANGERS: usize = 8;
const CONNECTIONS_FOR_EACH_DEVICE: usize = 4;
const STREAMS: u32 = 8;
const RECEIVE_WINDOW: u32 = 2 << 20;

fn main() {
    if let Err(error) = run() {
        eprintln!("{error:#}");
        // Returning would wait for the thread that reads standard input.
        std::process::exit(1);
    }
}

#[tokio::main]
async fn run() -> Result<()> {
    let directory = PathBuf::from(
        std::env::args()
            .nth(1)
            .context("usage: ase-link <directory>, with the relay on standard input")?,
    );
    let mut relay = String::new();
    std::io::stdin().lock().read_line(&mut relay)?;
    let relay = match relay.trim() {
        "" => None,
        relay => Some(parse_relay(relay)?),
    };
    std::thread::spawn(exit_with_the_node);

    let key = load_key(&directory.join("device.key"))?;
    let own_relay = relay.as_ref().map(|relay| relay.url.clone());
    let endpoint = bind_to_saved_port(key, relay, &directory.join("port")).await?;
    let outgoing = directory.join("link.socket");
    let _ = std::fs::remove_file(&outgoing);
    let listener = UnixListener::bind(&outgoing).context("opening link.socket")?;
    println!("{}", endpoint.id());

    let link = Arc::new(Link {
        endpoint,
        own_relay,
        node: directory.join("peer.socket"),
        connections: Mutex::default(),
        handshakes: Arc::new(Semaphore::new(HANDSHAKES)),
        strangers: Arc::new(Semaphore::new(STRANGERS)),
        devices: Mutex::default(),
    });
    tokio::join!(
        accept_from_node(link.clone(), listener),
        accept_from_devices(link)
    );
    bail!("the endpoint was closed")
}

fn exit_with_the_node() {
    let _ = std::io::copy(&mut std::io::stdin().lock(), &mut std::io::sink());
    std::process::exit(0);
}

fn load_key(path: &Path) -> Result<SecretKey> {
    match std::fs::read_to_string(path) {
        Ok(text) => text.trim().parse().context("reading device.key"),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => {
            let key = SecretKey::generate();
            let mut file = std::fs::OpenOptions::new()
                .write(true)
                .create_new(true)
                .mode(0o600)
                .open(path)?;
            let text: String = key
                .to_bytes()
                .iter()
                .map(|byte| format!("{byte:02x}"))
                .collect();
            std::io::Write::write_all(&mut file, text.as_bytes())?;
            Ok(key)
        }
        Err(error) => Err(error).context("reading device.key"),
    }
}

/// Without a relay, a device on another network is only found again at an address it had before.
async fn bind_to_saved_port(
    key: SecretKey,
    relay: Option<RelayConfig>,
    path: &Path,
) -> Result<Endpoint> {
    let saved = std::fs::read_to_string(path)
        .ok()
        .and_then(|text| text.trim().parse().ok())
        .unwrap_or(0);
    let endpoint = match bind(key.clone(), relay.clone(), saved).await {
        Err(error) if saved != 0 => {
            eprintln!("port {saved} is not available, so another is used: {error:#}");
            bind(key, relay, 0).await?
        }
        bound => bound?,
    };
    let bound = endpoint
        .bound_sockets()
        .into_iter()
        .find(SocketAddr::is_ipv4)
        .context("no IPv4 port was opened")?
        .port();
    if bound != saved
        && let Err(error) = std::fs::write(path, bound.to_string())
    {
        eprintln!("saving the port: {error}");
    }
    Ok(endpoint)
}

async fn bind(key: SecretKey, relay: Option<RelayConfig>, port: u16) -> Result<Endpoint> {
    let mode = match relay {
        Some(relay) => RelayMode::Custom(RelayMap::from_iter([relay])),
        None => RelayMode::Disabled,
    };
    let resolver = DnsResolver::builder()
        .with_system_defaults()
        .with_fallback_mode(FallbackMode::Never)
        .build();
    let transport = QuicTransportConfig::builder()
        .max_concurrent_uni_streams(0u32.into())
        .max_concurrent_bidi_streams(STREAMS.into())
        .receive_window(RECEIVE_WINDOW.into())
        .build();
    let endpoint = Endpoint::builder(presets::Minimal)
        .secret_key(key)
        .alpns(vec![PROTOCOL.to_vec()])
        .relay_mode(mode)
        .transport_config(transport)
        .dns_resolver(resolver)
        .proxy_from_env()
        .ca_tls_config(
            // SSL_CERT_FILE can name a file with only a proxy's certificate.
            CaTlsConfig::system().with_extra_roots(TLS_SERVER_ROOT_CERTS.iter().cloned()),
        )
        .portmapper_config(PortmapperConfig::Disabled)
        .bind_addr((Ipv4Addr::UNSPECIFIED, port))?
        .bind()
        .await?;
    match MdnsAddressLookup::builder().build(endpoint.id()) {
        Ok(lookup) => endpoint.address_lookup()?.add(LocalAddresses(lookup)),
        Err(error) => eprintln!("finding devices on this network is off: {error}"),
    }
    Ok(endpoint)
}

/// Anyone on the network can announce any device, so an announced relay must not be contacted.
#[derive(Debug)]
struct LocalAddresses(MdnsAddressLookup);

impl AddressLookup for LocalAddresses {
    fn publish(&self, data: &EndpointData) {
        self.0.publish(&without_relays(data));
    }

    fn resolve(&self, device: EndpointId) -> Option<BoxStream<Result<Item, LookupError>>> {
        let found = self.0.resolve(device)?;
        Some(Box::pin(found.map(|item| {
            item.map(|item| {
                let mut info = item.endpoint_info().clone();
                info.data = without_relays(&info.data);
                Item::new(info, item.provenance(), item.last_updated())
            })
        })))
    }
}

fn without_relays(data: &EndpointData) -> EndpointData {
    let mut data = data.clone();
    data.clear_relay_urls();
    data
}

struct Link {
    endpoint: Endpoint,
    own_relay: Option<RelayUrl>,
    node: PathBuf,
    connections: Mutex<HashMap<EndpointId, Arc<Mutex<Option<Connection>>>>>,
    handshakes: Arc<Semaphore>,
    strangers: Arc<Semaphore>,
    devices: Mutex<HashMap<EndpointId, Arc<Semaphore>>>,
}

impl Link {
    async fn open(
        &self,
        Destination {
            device,
            relay,
            addresses,
        }: Destination,
    ) -> Result<(SendStream, RecvStream)> {
        let slot = self
            .connections
            .lock()
            .await
            .entry(device)
            .or_default()
            .clone();
        let mut current = slot.lock_owned().await;
        if let Some(connection) = current
            .as_ref()
            .filter(|connection| connection.close_reason().is_none())
            && let Ok(Ok(streams)) = timeout(Duration::from_secs(2), connection.open_bi()).await
        {
            return Ok(streams);
        }
        let mut address = EndpointAddr::new(device);
        for direct in addresses {
            address = address.with_ip_addr(direct);
        }
        if let Some(relay) = relay {
            address = address.with_relay_url(relay.url.clone());
            if self.own_relay.as_ref() != Some(&relay.url) {
                self.endpoint
                    .insert_relay(relay.url.clone(), Arc::new(relay))
                    .await;
            }
        }
        let endpoint = self.endpoint.clone();
        // The node gives up before a slow connection is ready. The attempt goes on for its next try.
        let attempt = tokio::spawn(async move {
            let connection = timeout(CONNECT_LIMIT, endpoint.connect(address, PROTOCOL))
                .await
                .context("the device did not answer")??;
            *current = Some(connection.clone());
            anyhow::Ok(connection)
        });
        Ok(attempt.await??.open_bi().await?)
    }
}

async fn accept_from_node(link: Arc<Link>, listener: UnixListener) {
    loop {
        match listener.accept().await {
            Ok((stream, _)) => {
                let link = link.clone();
                tokio::spawn(async move { connect_for_node(link, stream).await });
            }
            Err(error) => {
                eprintln!("accepting from the node: {error}");
                sleep(ACCEPT_PAUSE).await;
            }
        }
    }
}

async fn connect_for_node(link: Arc<Link>, stream: UnixStream) -> Result<()> {
    let mut stream = BufReader::new(stream);
    let mut line = String::new();
    timeout(HANDSHAKE_LIMIT, stream.read_line(&mut line)).await??;
    if line == "addresses\n" {
        let addresses: Vec<String> = link
            .endpoint
            .addr()
            .ip_addrs()
            .map(|address| address.to_string())
            .collect();
        stream
            .write_all(format!("{}\n", addresses.join(" ")).as_bytes())
            .await?;
        return Ok(());
    }
    let opened = match parse_destination(&line) {
        Ok(destination) => tokio::select! {
            opened = link.open(destination) => opened,
            _ = stream.fill_buf() => bail!("the node gave up"),
        },
        Err(error) => Err(error),
    };
    let (mut send, receive) = match opened {
        Ok(streams) => streams,
        Err(error) => {
            let reason = format!("{error:#}").replace('\n', " ");
            stream.write_all(format!("{reason}\n").as_bytes()).await?;
            return Ok(());
        }
    };
    stream.write_all(b"ok\n").await?;
    let (mut from_node, mut to_node) = tokio::io::split(stream);
    let mut receive = BufReader::new(receive);
    timeout(STREAM_LIMIT, async {
        tokio::select! {
            answered = copy_buf(&mut receive, &mut to_node) => answered,
            gave_up = copy(&mut from_node, &mut send) => gave_up,
        }
    })
    .await??;
    to_node.shutdown().await?;
    Ok(())
}

struct Destination {
    device: EndpointId,
    relay: Option<RelayConfig>,
    addresses: Vec<SocketAddr>,
}

fn parse_destination(line: &str) -> Result<Destination> {
    let mut parts = line.split_whitespace();
    let device = parts.next().context("no device was named")?.parse()?;
    let relay = match parts.next() {
        None | Some("-") => None,
        Some(relay) => Some(parse_relay(relay)?),
    };
    let addresses = parts.map(str::parse).collect::<Result<_, _>>()?;
    Ok(Destination {
        device,
        relay,
        addresses,
    })
}

fn parse_relay(text: &str) -> Result<RelayConfig> {
    let mut url: Url = text.parse().context("reading the relay address")?;
    let token = percent_decode_str(url.username())
        .decode_utf8()
        .context("reading the relay token")?
        .into_owned();
    if url.password().is_some() || url.set_username("").is_err() {
        bail!("the relay address takes only a token before the host");
    }
    let relay = RelayConfig::from(RelayUrl::from(url));
    Ok(if token.is_empty() {
        relay
    } else {
        relay.with_auth_token(token)
    })
}

async fn accept_from_devices(link: Arc<Link>) {
    while let Some(incoming) = link.endpoint.accept().await {
        let Ok(slot) = link.handshakes.clone().try_acquire_owned() else {
            incoming.refuse();
            continue;
        };
        let link = link.clone();
        tokio::spawn(async move {
            let accepted = timeout(HANDSHAKE_LIMIT, accept(incoming)).await;
            drop(slot);
            if let Ok(Ok(connection)) = accepted {
                let _ = serve(&link, &connection).await;
                connection.close(0u32.into(), b"");
            }
        });
    }
}

async fn accept(incoming: Incoming) -> Result<Connection> {
    Ok(incoming.accept()?.await?)
}

async fn serve(link: &Link, connection: &Connection) -> Result<()> {
    let device = connection.remote_id();
    if !introduce(&link.node, device).await?.paired {
        let _slot = link.strangers.try_acquire()?;
        return timeout(STRANGER_LIMIT, serve_stranger(link, connection)).await?;
    }
    let slots = link
        .devices
        .lock()
        .await
        .entry(device)
        .or_insert_with(|| Arc::new(Semaphore::new(CONNECTIONS_FOR_EACH_DEVICE)))
        .clone();
    let _slot = slots.try_acquire()?;
    loop {
        let (send, receive) = connection.accept_bi().await?;
        let node = introduce(&link.node, device).await?;
        if !node.paired {
            bail!("the device was removed");
        }
        tokio::spawn(timeout(STREAM_LIMIT, hand_to_node(node, send, receive)));
    }
}

async fn serve_stranger(link: &Link, connection: &Connection) -> Result<()> {
    let (send, receive) = connection.accept_bi().await?;
    let node = introduce(&link.node, connection.remote_id()).await?;
    let mut send = hand_to_node(node, send, receive).await?;
    send.finish()?;
    send.stopped().await?;
    Ok(())
}

struct NodeStream {
    stream: BufReader<UnixStream>,
    paired: bool,
}

async fn introduce(node: &Path, device: EndpointId) -> Result<NodeStream> {
    let mut stream = BufReader::new(UnixStream::connect(node).await?);
    stream.write_all(format!("{device}\n").as_bytes()).await?;
    let mut standing = String::new();
    timeout(HANDSHAKE_LIMIT, stream.read_line(&mut standing)).await??;
    Ok(NodeStream {
        stream,
        paired: standing == "paired\n",
    })
}

async fn hand_to_node(
    node: NodeStream,
    mut send: SendStream,
    mut receive: RecvStream,
) -> Result<SendStream> {
    let (mut answer, mut request) = tokio::io::split(node.stream);
    let forward_request = async {
        copy(&mut receive, &mut request).await?;
        std::future::pending::<std::io::Result<u64>>().await
    };
    tokio::select! {
        answered = copy(&mut answer, &mut send) => answered?,
        failed = forward_request => failed?,
    };
    Ok(send)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn port_of(endpoint: &Endpoint) -> u16 {
        let sockets = endpoint.bound_sockets();
        sockets
            .iter()
            .find(|address| address.is_ipv4())
            .unwrap()
            .port()
    }

    #[tokio::test]
    async fn a_restarted_connector_keeps_its_port_unless_it_is_taken() {
        let path = std::env::temp_dir().join(format!("ase-link-port-{}", std::process::id()));
        let key = SecretKey::generate();

        let first = bind_to_saved_port(key.clone(), None, &path).await.unwrap();
        let port = port_of(&first);
        first.close().await;
        drop(first);
        let restarted = bind_to_saved_port(key.clone(), None, &path).await.unwrap();
        let while_taken = bind_to_saved_port(key, None, &path).await.unwrap();
        let saved = std::fs::read_to_string(&path).unwrap();
        std::fs::remove_file(&path).unwrap();

        assert_eq!(port_of(&restarted), port);
        assert_ne!(port_of(&while_taken), port);
        assert_eq!(saved, port_of(&while_taken).to_string());
    }

    #[test]
    fn a_relay_token_is_decoded_and_kept_out_of_the_relay_address() {
        let relay = parse_relay("https://abcd+ef==@relay.example.com").unwrap();

        assert_eq!(relay.auth_token.as_deref(), Some("abcd+ef=="));
        assert_eq!(relay.url, "https://relay.example.com".parse().unwrap());
    }

    #[test]
    fn a_relay_address_with_a_password_is_refused() {
        assert!(parse_relay("https://token:password@relay.example.com").is_err());
    }
}
