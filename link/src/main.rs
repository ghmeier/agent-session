use std::{
    collections::HashMap,
    os::unix::fs::OpenOptionsExt,
    path::{Path, PathBuf},
    sync::Arc,
    time::Duration,
};

use anyhow::{Context, Result, bail};
use iroh::{
    Endpoint, EndpointAddr, EndpointId, RelayConfig, RelayMap, RelayMode, RelayUrl, SecretKey,
    endpoint::{Connection, PortmapperConfig, RecvStream, SendStream, presets},
    tls::CaTlsConfig,
};
use iroh_mdns_address_lookup::MdnsAddressLookup;
use tokio::{
    io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader},
    net::{UnixListener, UnixStream},
    sync::{Mutex, Semaphore},
    time::timeout,
};
use url::Url;

const PROTOCOL: &[u8] = b"agent-session/1";
const CONNECT_LIMIT: Duration = Duration::from_secs(15);
const HANDSHAKE_LIMIT: Duration = Duration::from_secs(10);
const INCOMING_CONNECTIONS: usize = 64;

#[tokio::main]
async fn main() -> Result<()> {
    let mut arguments = std::env::args().skip(1);
    let directory = PathBuf::from(
        arguments
            .next()
            .context("usage: agent-session-link <directory> [relay url]")?,
    );
    let relay = arguments.next().map(|url| parse_relay(&url)).transpose()?;

    let key = load_key(&directory.join("device.key"))?;
    let own_relay = relay.as_ref().map(|relay| relay.url.clone());
    let endpoint = bind(key, relay).await?;
    let outgoing = directory.join("link.socket");
    let _ = std::fs::remove_file(&outgoing);
    let listener = UnixListener::bind(&outgoing).context("opening link.socket")?;
    println!("{}", endpoint.id());

    let link = Arc::new(Link {
        endpoint,
        own_relay,
        connections: Mutex::default(),
    });
    tokio::select! {
        result = accept_from_node(link.clone(), listener) => result,
        result = accept_from_devices(link, directory.join("peer.socket")) => result,
        _ = parent_ended() => Ok(()),
    }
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

async fn bind(key: SecretKey, relay: Option<RelayConfig>) -> Result<Endpoint> {
    let mode = match relay {
        Some(relay) => RelayMode::Custom(RelayMap::from_iter([relay])),
        None => RelayMode::Disabled,
    };
    let endpoint = Endpoint::builder(presets::Minimal)
        .secret_key(key)
        .alpns(vec![PROTOCOL.to_vec()])
        .relay_mode(mode)
        .proxy_from_env()
        .ca_tls_config(CaTlsConfig::system())
        .portmapper_config(PortmapperConfig::Disabled)
        .bind()
        .await?;
    match MdnsAddressLookup::builder().build(endpoint.id()) {
        Ok(lookup) => endpoint.address_lookup()?.add(lookup),
        Err(error) => eprintln!("finding devices on this network is off: {error}"),
    }
    Ok(endpoint)
}

async fn parent_ended() {
    let mut nothing = [0; 64];
    let mut input = tokio::io::stdin();
    while matches!(input.read(&mut nothing).await, Ok(count) if count > 0) {}
}

struct Link {
    endpoint: Endpoint,
    own_relay: Option<RelayUrl>,
    connections: Mutex<HashMap<EndpointId, Arc<Mutex<Option<Connection>>>>>,
}

impl Link {
    async fn open(
        &self,
        device: EndpointId,
        relay: Option<RelayConfig>,
    ) -> Result<(SendStream, RecvStream)> {
        let mut address = EndpointAddr::new(device);
        if let Some(relay) = relay {
            address = address.with_relay_url(relay.url.clone());
            if self.own_relay.as_ref() != Some(&relay.url) {
                self.endpoint
                    .insert_relay(relay.url.clone(), Arc::new(relay))
                    .await;
            }
        }
        let slot = self
            .connections
            .lock()
            .await
            .entry(address.id)
            .or_default()
            .clone();
        let mut current = slot.lock().await;
        if let Some(connection) = current
            .as_ref()
            .filter(|connection| connection.close_reason().is_none())
            && let Ok(Ok(streams)) = timeout(Duration::from_secs(2), connection.open_bi()).await
        {
            return Ok(streams);
        }
        let connection = timeout(CONNECT_LIMIT, self.endpoint.connect(address, PROTOCOL))
            .await
            .context("the device did not answer")??;
        let streams = connection.open_bi().await?;
        *current = Some(connection);
        Ok(streams)
    }
}

async fn accept_from_node(link: Arc<Link>, listener: UnixListener) -> Result<()> {
    loop {
        let (stream, _) = listener.accept().await?;
        let link = link.clone();
        tokio::spawn(async move { connect_for_node(link, stream).await });
    }
}

async fn connect_for_node(link: Arc<Link>, stream: UnixStream) -> Result<()> {
    let mut stream = BufReader::new(stream);
    let mut line = String::new();
    timeout(HANDSHAKE_LIMIT, stream.read_line(&mut line)).await??;
    let opened = match parse_address(&line) {
        Ok((device, relay)) => link.open(device, relay).await,
        Err(error) => Err(error),
    };
    match opened {
        Ok((send, receive)) => {
            stream.write_all(b"ok\n").await?;
            pipe(stream, send, receive).await
        }
        Err(error) => {
            let reason = format!("{error:#}").replace('\n', " ");
            stream.write_all(format!("{reason}\n").as_bytes()).await?;
            Ok(())
        }
    }
}

fn parse_address(line: &str) -> Result<(EndpointId, Option<RelayConfig>)> {
    let mut parts = line.split_whitespace();
    let device = parts.next().context("no device was named")?.parse()?;
    let relay = parts.next().map(parse_relay).transpose()?;
    if parts.next().is_some() {
        bail!("too much after the device");
    }
    Ok((device, relay))
}

fn parse_relay(text: &str) -> Result<RelayConfig> {
    let mut url: Url = text.parse().context("reading the relay address")?;
    let token = url.username().to_owned();
    if url.set_username("").is_err() {
        bail!("the relay address has no host");
    }
    let relay = RelayConfig::from(RelayUrl::from(url));
    Ok(if token.is_empty() {
        relay
    } else {
        relay.with_auth_token(token)
    })
}

async fn accept_from_devices(link: Arc<Link>, node: PathBuf) -> Result<()> {
    let slots = Arc::new(Semaphore::new(INCOMING_CONNECTIONS));
    while let Some(incoming) = link.endpoint.accept().await {
        let Ok(slot) = slots.clone().try_acquire_owned() else {
            incoming.refuse();
            continue;
        };
        let node = node.clone();
        tokio::spawn(async move {
            let _slot = slot;
            let connection = timeout(HANDSHAKE_LIMIT, async {
                anyhow::Ok(incoming.accept()?.await?)
            })
            .await??;
            while let Ok((send, receive)) = connection.accept_bi().await {
                tokio::spawn(hand_to_node(
                    node.clone(),
                    connection.remote_id(),
                    send,
                    receive,
                ));
            }
            anyhow::Ok(())
        });
    }
    Ok(())
}

async fn hand_to_node(
    node: PathBuf,
    device: EndpointId,
    send: SendStream,
    receive: RecvStream,
) -> Result<()> {
    let mut stream = UnixStream::connect(node).await?;
    stream.write_all(format!("{device}\n").as_bytes()).await?;
    pipe(BufReader::new(stream), send, receive).await
}

async fn pipe(
    mut stream: BufReader<UnixStream>,
    send: SendStream,
    receive: RecvStream,
) -> Result<()> {
    let mut remote = tokio::io::join(receive, send);
    tokio::io::copy_bidirectional(&mut stream, &mut remote).await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_relay_token_is_kept_out_of_the_relay_address() {
        let relay = parse_relay("https://secret@relay.example.com").unwrap();

        assert_eq!(relay.auth_token.as_deref(), Some("secret"));
        assert_eq!(relay.url, "https://relay.example.com".parse().unwrap());
    }
}
