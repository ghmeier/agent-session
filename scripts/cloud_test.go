package scripts

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	fakeCurl = `#!/bin/sh
while [ $# -gt 1 ]; do
	[ "$1" = -o ] && output=$2
	shift
done
[ -z "$output" ] && cat "$RELEASE/${1##*/}" && exit "$CURL_RESULT"
echo "curl $1" >> "$CALLS"
cp "$RELEASE/${1##*/}" "$output"
`
	fakeGitHub = `#!/bin/sh
[ "$1" = auth ] && { [ -n "$GH_TOKEN$GITHUB_TOKEN" ] || [ -e "${GH_CONFIG_DIR:-$HOME/.config/gh}/hosts.yml" ]; }
`
	fakeUname = `#!/bin/sh
[ "$1" = -s ] && echo "$SYSTEM" || echo "$MACHINE"
`
	fakeProgram = `#!/bin/sh
[ "$2" = --help ] && echo "Usage: apl setup [options]" && exit
echo "${0##*/} $* $ASE_JOIN" >> "$CALLS"
`
	aplInstaller = `printf '%s' "$FAKE_PROGRAM" > "$APL_INSTALL_DIR/apl" && chmod 755 "$APL_INSTALL_DIR/apl"`
	archiveName  = "agent-session_1.2.3_linux_amd64.tar.gz"
	aseCall      = "ase setup --yes \n"
	aplCall      = "apl setup --yes \n"
)

type environment struct {
	*testing.T
	home, shared, tools, release, calls string
	system, machine                     string
	variables                           []string
}

func newEnvironment(t *testing.T) environment {
	t.Helper()
	environment := environment{T: t, home: t.TempDir(), shared: t.TempDir(), tools: t.TempDir(), release: t.TempDir(), system: "Linux", machine: "x86_64"}
	environment.calls = filepath.Join(environment.home, "calls")
	environment.write(filepath.Join(environment.tools, "curl"), fakeCurl)
	environment.write(filepath.Join(environment.tools, "uname"), fakeUname)
	environment.write(filepath.Join(environment.release, "install.sh"), aplInstaller)
	environment.publish(archiveName)
	return environment
}

func (environment environment) publish(archive string) {
	environment.Helper()
	environment.publishProgram(archive, fakeProgram)
}

func (environment environment) publishProgram(archive, program string) {
	environment.Helper()
	contents := environment.TempDir()
	environment.write(filepath.Join(contents, "ase"), program)
	environment.write(filepath.Join(contents, "ase-link"), program)
	path := filepath.Join(environment.release, archive)
	if output, err := exec.Command("tar", "-czf", path, "-C", contents, "ase", "ase-link").CombinedOutput(); err != nil {
		environment.Fatalf("%v: %s", err, output)
	}
	sum := sha256.Sum256([]byte(environment.read(path)))
	environment.write(filepath.Join(environment.release, "checksums.txt"), fmt.Sprintf("%x  other.tar.gz\n%x  %s\n", sha256.Sum256(nil), sum, archive))
}

func (environment environment) write(path, content string) {
	environment.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		environment.Fatal(err)
	}
}

func (environment environment) read(path string) string {
	environment.Helper()
	content, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		environment.Fatal(err)
	}
	return string(content)
}

func (environment environment) script() string {
	environment.Helper()
	const programs = "programs=/usr/local/bin\n"
	script := environment.read("cloud.sh")
	if !strings.Contains(script, programs) {
		environment.Fatalf("the script has no line %q to replace", programs)
	}
	return strings.Replace(script, programs, "programs="+environment.shared+"\n", 1)
}

func (environment environment) run(script string) (problems string, err error) {
	command := exec.Command("sh")
	command.Stdin = strings.NewReader(script)
	return environment.start(command)
}

func (environment environment) start(command *exec.Cmd) (problems string, err error) {
	command.Env = append([]string{
		"HOME=" + environment.home, "PATH=" + environment.tools + ":/usr/bin:/bin", "ASE_JOIN=secret",
		"RELEASE=" + environment.release, "CALLS=" + environment.calls, "FAKE_PROGRAM=" + fakeProgram,
		"SYSTEM=" + environment.system, "MACHINE=" + environment.machine,
	}, environment.variables...)
	var written bytes.Buffer
	command.Stderr = &written
	err = command.Run()
	return written.String(), err
}

func (environment environment) setups() string {
	var setups strings.Builder
	for line := range strings.Lines(environment.read(environment.calls)) {
		if !strings.HasPrefix(line, "curl ") {
			setups.WriteString(line)
		}
	}
	return setups.String()
}

func TestCloudScriptSetsUpBothToolsOnEveryPlatform(t *testing.T) {
	for _, platform := range []struct{ system, machine, archive string }{
		{"Linux", "x86_64", archiveName},
		{"Linux", "aarch64", "agent-session_1.2.3_linux_arm64.tar.gz"},
		{"Darwin", "x86_64", "agent-session_1.2.3_darwin_amd64.tar.gz"},
		{"Darwin", "arm64", "agent-session_1.2.3_darwin_arm64.tar.gz"},
	} {
		t.Run(platform.system+" "+platform.machine, func(t *testing.T) {
			environment := newEnvironment(t)
			environment.system, environment.machine = platform.system, platform.machine
			environment.publish(platform.archive)

			for range 2 {
				if problems, err := environment.run(environment.script()); err != nil || problems != "" {
					t.Fatalf("the script answered %v: %s", err, problems)
				}
			}

			if setups := environment.setups(); setups != strings.Repeat(aseCall+aplCall, 2) {
				t.Errorf("the script ran\n%s", setups)
			}
			if !strings.Contains(environment.read(environment.calls), "/releases/download/v1.2.3/"+platform.archive+"\n") {
				t.Errorf("the script ran\n%s", environment.read(environment.calls))
			}
			if environment.read(filepath.Join(environment.shared, "ase-link")) != fakeProgram {
				t.Error("ase-link is not installed")
			}
		})
	}
}

func TestCloudScriptContinuesAfterAProblem(t *testing.T) {
	for _, example := range []struct{ name, file, content, problem, setups string }{
		{"the archive is not the published one", archiveName, "other", "the checksum of " + archiveName + " is wrong", aplCall},
		{"ase is not published", "checksums.txt", "", "installing ase failed", aplCall},
		{"the installer of apl fails", "install.sh", "exit 1", "installing apl failed", aseCall},
		{"apl has no setup command", "install.sh", `printf '#!/bin/sh\necho "Usage: apl [options]"' > "$APL_INSTALL_DIR/apl"; chmod 755 "$APL_INSTALL_DIR/apl"`, "this version of apl has no setup command", aseCall},
	} {
		t.Run(example.name, func(t *testing.T) {
			environment := newEnvironment(t)
			environment.write(filepath.Join(environment.release, example.file), example.content)

			problems, err := environment.run(environment.script())

			if err != nil || !strings.Contains(problems, example.problem) {
				t.Errorf("the script answered %v: %s", err, problems)
			}
			if setups := environment.setups(); setups != example.setups {
				t.Errorf("the script ran\n%s", setups)
			}
		})
	}
}

func TestCloudScriptUsesTheHomeDirectoryWithoutASharedOne(t *testing.T) {
	environment := newEnvironment(t)
	environment.shared = filepath.Join(environment.shared, "missing")

	problems, err := environment.run(environment.script())

	programs := filepath.Join(environment.home, ".local", "bin")
	if err != nil || !strings.Contains(problems, programs+" is not on your PATH") {
		t.Errorf("the script answered %v: %s", err, problems)
	}
	if environment.read(filepath.Join(programs, "ase")) != fakeProgram || environment.setups() != aseCall+aplCall {
		t.Errorf("the script ran\n%s", environment.setups())
	}
}

func TestCloudScriptInstallsAplWhenGitHubCannotVerifyIt(t *testing.T) {
	environment := newEnvironment(t)
	environment.write(filepath.Join(environment.tools, "gh"), fakeGitHub)
	environment.write(filepath.Join(environment.release, "install.sh"), "if gh auth status; then gh attestation verify || exit 1; fi\n"+aplInstaller)
	logins := filepath.Join(environment.home, ".config", "gh")
	if err := os.MkdirAll(logins, 0o755); err != nil {
		t.Fatal(err)
	}
	environment.write(filepath.Join(logins, "hosts.yml"), "github.com:")
	environment.variables = []string{"GH_TOKEN=token", "GITHUB_TOKEN=token"}

	problems, err := environment.run(environment.script())

	if err != nil || problems != "" || environment.setups() != aseCall+aplCall {
		t.Errorf("the script answered %v: %s", err, problems)
	}
}

func TestCloudScriptEndsAStepThatHangs(t *testing.T) {
	if exec.Command("env", "PATH=/usr/bin:/bin", "timeout", "1", "true").Run() != nil {
		t.Skip("there is no timeout program")
	}
	const seconds = "seconds_for_each_tool=110\n"
	hanging := "#!/bin/sh\necho 'Usage: apl setup'\n[ \"$2\" = --help ] || sleep 30\n"
	for _, example := range []struct {
		name, problem, setups string
		hang                  func(environment)
	}{
		{"the installer of apl", "installing apl failed", aseCall, func(environment environment) {
			environment.write(filepath.Join(environment.release, "install.sh"), "sleep 30")
		}},
		{"apl setup", "apl setup --yes failed", aseCall, func(environment environment) {
			environment.variables[0] = "FAKE_PROGRAM=" + hanging
		}},
		{"ase setup", "ase setup --yes failed", aplCall, func(environment environment) {
			environment.publishProgram(archiveName, hanging)
		}},
	} {
		t.Run(example.name, func(t *testing.T) {
			environment := newEnvironment(t)
			environment.variables = []string{"FAKE_PROGRAM=" + fakeProgram}
			example.hang(environment)
			script := environment.script()
			if !strings.Contains(script, seconds) {
				t.Fatalf("the script has no line %q to replace", seconds)
			}
			started := time.Now()

			problems, err := environment.run(strings.Replace(script, seconds, "seconds_for_each_tool=3\n", 1))

			if err != nil || !strings.Contains(problems, example.problem) || time.Since(started) > 20*time.Second {
				t.Errorf("the script answered %v after %v: %s", err, time.Since(started), problems)
			}
			if setups := environment.setups(); setups != example.setups {
				t.Errorf("the script ran\n%s", setups)
			}
		})
	}
}

func TestSetupLineDoesNothingWhenTheDownloadIsCutOff(t *testing.T) {
	environment := newEnvironment(t)
	line := environment.setupLine()
	script := environment.script()
	environment.variables = []string{"CURL_RESULT=18"}

	end := 0
	for part := range strings.Lines(script) {
		environment.write(filepath.Join(environment.release, "cloud.sh"), script[:end+len(part)/2])
		if problems, err := environment.start(exec.Command("bash", "-e", "-o", "pipefail", "-c", line)); err != nil {
			t.Fatalf("the line answered %v: %s", err, problems)
		}
		end += len(part)
	}

	if calls := environment.read(environment.calls); calls != "" {
		t.Errorf("a part of the script ran\n%s", calls)
	}
	if installed, err := os.ReadDir(environment.shared); err != nil || len(installed) > 0 {
		t.Errorf("a part of the script installed %v, %v", installed, err)
	}
}

func (environment environment) setupLine() string {
	environment.Helper()
	for line := range strings.Lines(environment.read("../README.md")) {
		if strings.HasPrefix(line, "curl ") && strings.Contains(line, "/cloud.sh") {
			if !strings.Contains(environment.read("cloud.sh"), "#   "+line) {
				environment.Error("the script names another line than the README")
			}
			return line
		}
	}
	environment.Fatal("the README has no setup line")
	return ""
}

func TestCloudEnrollmentSecretGoesOnlyToBootstrap(t *testing.T) {
	env := newEnvironment(t)
	env.variables = []string{"ASE_ENROLL=setup-secret", "ase_credential=old"}
	env.write(filepath.Join(env.tools, "curl"), strings.Replace(fakeCurl, "#!/bin/sh", `#!/bin/sh
[ -z "$ASE_ENROLL$ase_credential" ] || exit 9`, 1))
	program := `#!/bin/sh
[ -z "$ase_credential" ] || exit 3
if [ "$1 $2" = "device bootstrap" ]; then
 [ "$#" = 2 ] && [ "$ASE_ENROLL" = setup-secret ] && [ -z "$ASE_JOIN" ] || exit 1
 echo bootstrap >> "$CALLS"
 exit
fi
[ -z "$ASE_ENROLL" ] || exit 2
` + fakeProgram
	env.publishProgram(archiveName, program)
	env.variables = append(env.variables, "FAKE_PROGRAM="+program)
	problems, err := env.run(env.script())
	if err != nil || problems != "" || env.setups() != "bootstrap\n"+aseCall+aplCall {
		t.Fatalf("setup failed: %v %s %s", err, problems, env.setups())
	}
	env.write(env.calls, "")
	problems, err = env.run("set -ax\n" + env.script())
	if err != nil || strings.Contains(problems, "setup-secret") || env.setups() != "bootstrap\n"+aseCall+aplCall {
		t.Fatal("shell tracing or automatic export disclosed the credential or broke setup")
	}
}

func TestCloudEnrollmentFailureStopsSetup(t *testing.T) {
	for _, tc := range []struct {
		name, credential, failure, problem string
	}{
		{"empty", "", "", "ASE_ENROLL is empty"},
		{"install", "setup-secret", "install", "installing ase failed"},
		{"bootstrap", "setup-secret", "device bootstrap", "cloud enrollment failed"},
		{"setup", "setup-secret", "setup --yes", "ase setup --yes failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnvironment(t)
			env.variables = []string{"ASE_ENROLL=" + tc.credential, "FAIL=" + tc.failure}
			if tc.failure == "install" {
				env.write(filepath.Join(env.release, "checksums.txt"), "")
			} else {
				env.publishProgram(archiveName, `#!/bin/sh
[ "$*" = "$FAIL" ] && exit 1
[ "$*" = "device bootstrap" ] && exit 0
`+fakeProgram)
			}
			problems, err := env.run(env.script())
			if err == nil || !strings.Contains(problems, tc.problem) || strings.Contains(problems, "setup-secret") || env.setups() != "" {
				t.Fatalf("wrong failure: %v, %s, setups %q", err, problems, env.setups())
			}
		})
	}
}

func TestCloudInstallerRefusesCachedTicketEvenWithoutSecret(t *testing.T) {
	for _, custom := range []bool{false, true} {
		env := newEnvironment(t)
		dir := filepath.Join(env.home, ".local", "state", "agent-session")
		if custom {
			dir = filepath.Join(env.home, "custom state")
			env.variables = []string{"AGENT_SESSION_HOME=" + dir, "ASE_ENROLL=setup-secret"}
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "cloud.json")
		env.write(path, "old ticket")
		problems, err := env.run(env.script())
		if err == nil || !strings.Contains(problems, "cached cloud enrollment") || env.read(env.calls) != "" || env.read(path) != "old ticket" {
			t.Fatalf("expected cached state to stop installation: %v, %s, calls %q", err, problems, env.read(env.calls))
		}
	}
}
