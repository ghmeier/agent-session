package main

import (
	"fmt"
	"slices"
	"strings"
)

const usage = `ase lets agent sessions message each other by the work they are on.

  ase setup                   set up supported agents, or see what is missing with --check
  ase who                     list the sessions and mailboxes that you can send to
  ase inbox                   list what your sessions wait for you to answer
  ase send <to> [message]     send to the session on a branch, ticket key, pull request, or plan, or answer a message
  ase device                  list your paired devices, or pair another

ase help <command> explains one of them. For programs, ase who and ase inbox print JSON with --json.
`

var details = map[string]string{
	"setup": `Usage: ase setup [--yes | --check]

Installs the agent-session plugin in Claude Code and Codex, whichever you have, and asks whether each may run ase
without your permission. Also installs Pi and Antigravity hooks when pi or agy is present. Running it again changes only what is missing.

  --yes     agree to those permissions without being asked, for scripts
  --check   change nothing, and exit with 1 if something is missing
`,
	"who": `Usage: ase who [--json]

Lists the sessions on this device and on paired ones, the most recently active first. WORK shows the branch where a
session last edited files, if it is another one than BRANCH, and the latest pull request and plan that it named. You can
send to any of those, to its branch, or to its session id.

  --json   print the sessions and mailboxes for a program. For the sessions on this device it includes the last reply, the
           usage limit, and the pull requests worked on. Paired devices do not get those.
`,
	"send": `Usage: ase send <to> [message]

<to> is one of:
  a branch, or a ticket key in its name    issue-12
  a pull request                           acme/storefront#12, or its address
  an agent-plan document                   its file, or a word of its file name
  a session id from ase who                6a81c76c
  a program's mailbox                      @opr, or @opr@<device>
  a message, to answer it                  message:<id>, which is printed with each message a session receives
  a question, to answer it                 question:<id>, from ase inbox

If several sessions are on the work, one on the branch comes first. If none does, the message waits up to 7 days for one.
A message that is not on the command line is read from standard input.

Answer a question with the text of an option, or of several with a comma between them if it takes several, or in your own
words if it takes free text. A permission is given only by its exact option, such as "Allow once", and only for this one
time. Any other text refuses it and tells the session why. Answering a question is refused inside an agent session, and
in a program that was started from one, so that you decide. That does not stop an agent that you let run any command
without asking.

  --from @<name>   before <to>: send as a program, which reads the answers with ase inbox @<name>
`,
	"device": `Usage: ase device [command]

Without a command, lists the paired devices, and those that are reached through one of them.

To pair a computer that you keep, including one that hosts cloud sessions, once:
  invite                print a code that pairs one other device, within 10 minutes
  join <code>           on the other device: pair with the one that printed the code
  remove <name>         unpair a device

Pairing covers every session on both computers. Devices paired with the same computer also reach each other through
it. So on a computer that you share, everyone who pairs with it can see and message each other's sessions.

To pair cloud sessions that start on a new machine each time, such as Claude Code on the web:
  invite --reusable --name <env>  print a code to save in that cloud environment's settings. Each new machine pairs
                                  by itself, and leaves after 24 hours
  revoke <env>                    stop the code from working, and unpair the machines that used it

To connect devices that are not on the same network or tailnet:
  relay <url|off>       set the relay that they connect through

Less common, for cloud sessions:
  hub <device>          let another of your paired devices accept them too, while this one is asleep
  bootstrap             in a trusted setup script: enroll the machine with the code in ASE_ENROLL
  events                list recent membership changes
`,
	"inbox": `Usage: ase inbox [@<name>] [--json]

Lists what the sessions on this device wait for you to answer: permissions, plans and questions, each with the command
that answers it. Those of background subagents are not there, because they can be answered only in the terminal.

With @<name>, prints that program's messages of the last 7 days, always as JSON. While a program reads its mailbox at
least once a minute, new sessions are told that they can write to it.

  --json   print the questions in the same form as a program's messages
`,
	"hook": `Usage: ase hook <agent> [--wait]

Pass a lowercase agent name and one JSON object on stdin for each event, for example:
  {"hook_event_name":"SessionStart","session_id":"unique-id","cwd":"/path/to/repo"}

Use a stable, unique session_id. Run the command as a child of the session process.
SessionStart, UserPromptSubmit (with prompt) and PostToolUse return any pending text in
hookSpecificOutput.additionalContext. Add it to the conversation. Interrupt marks the session
idle without reading mail. Stop can instead return decision "block" with a reason to continue.
SessionEnd removes the session. The antigravity adapter uses native Antigravity payloads.
--wait is for Claude Code's asynchronous wake hook.
`,
	"node": `Usage: ase node

Serves this device's sessions. It starts by itself.
`,
}

func isHelp(argument string) bool { return argument == "--help" || argument == "-h" }

func asksForHelp(arguments []string) bool {
	return len(arguments) > 0 && len(arguments) <= 2 && isHelp(arguments[len(arguments)-1])
}

func helpFor(command string) (string, error) {
	if text, found := details[command]; found {
		return text, nil
	}
	return "", unknownCommand(command)
}

func unknownCommand(command string) error {
	return fmt.Errorf("there is no command %q; run ase help", command)
}

func misused(command, problem string) error {
	usage, _, _ := strings.Cut(details[command], "\n")
	return fmt.Errorf("%s\n%s\nase help %s explains it", problem, usage, command)
}

func withoutArguments(command string, arguments []string) error {
	if len(arguments) > 0 {
		return misused(command, fmt.Sprintf("%s does not take %q", command, strings.Join(arguments, " ")))
	}
	return nil
}

func optionsOf(command string, arguments []string, known ...string) (map[string]bool, error) {
	given := map[string]bool{}
	for _, argument := range arguments {
		if !slices.Contains(known, argument) {
			return nil, misused(command, fmt.Sprintf("%s does not take %q", command, argument))
		}
		given[argument] = true
	}
	return given, nil
}
