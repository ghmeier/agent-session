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
)

const (
	fakeCurl = `#!/bin/sh
while [ $# -gt 1 ]; do
	[ "$1" = -o ] && output=$2
	shift
done
echo "curl $1" >> "$CALLS"
cp "$RELEASE/${1##*/}" "$output"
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
	contents := environment.TempDir()
	environment.write(filepath.Join(contents, "ase"), fakeProgram)
	environment.write(filepath.Join(contents, "ase-link"), fakeProgram)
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
	command.Env = []string{
		"HOME=" + environment.home, "PATH=" + environment.tools + ":/usr/bin:/bin", "ASE_JOIN=secret",
		"RELEASE=" + environment.release, "CALLS=" + environment.calls, "FAKE_PROGRAM=" + fakeProgram,
		"SYSTEM=" + environment.system, "MACHINE=" + environment.machine,
	}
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

func TestCloudScriptDoesNothingWhenItIsCutOff(t *testing.T) {
	environment := newEnvironment(t)
	script := environment.script()

	end := 0
	for line := range strings.Lines(script) {
		_, _ = environment.run(script[:end+len(line)/2])
		end += len(line)
	}

	if calls := environment.read(environment.calls); calls != "" {
		t.Errorf("a part of the script ran\n%s", calls)
	}
	if installed, err := os.ReadDir(environment.shared); err != nil || len(installed) > 0 {
		t.Errorf("a part of the script installed %v, %v", installed, err)
	}
}
