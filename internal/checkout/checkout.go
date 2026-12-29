package checkout

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// agent-plan keeps its documents in a checkout of their own.
const plansDirectory = ".apl"

type Checkout struct {
	Root       string
	Repository string
	Branch     string
}

func At(directory string) Checkout {
	root := git(directory, "rev-parse", "--show-toplevel")
	if root == "" {
		return Checkout{}
	}
	repository := repositoryOf(git(directory, "remote", "get-url", "origin"))
	if repository == "" {
		repository = filepath.Base(root)
	}
	return Checkout{Root: root, Repository: repository, Branch: git(directory, "branch", "--show-current")}
}

var usualDefaultBranches = []string{"main", "master"}

func WorkBranchOf(file string) (Checkout, bool) {
	directory := filepath.Dir(file)
	found := At(directory)
	if found.Branch == "" || filepath.Base(found.Root) == plansDirectory {
		return Checkout{}, false
	}
	if remoteDefault := git(directory, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); remoteDefault != "" {
		return found, remoteDefault != "origin/"+found.Branch
	}
	return found, !slices.Contains(usualDefaultBranches, found.Branch)
}

func git(directory string, arguments ...string) string {
	output, err := exec.Command("git", append([]string{"-C", directory}, arguments...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func repositoryOf(remote string) string {
	remote = strings.TrimSuffix(strings.TrimSuffix(remote, "/"), ".git")
	parts := strings.FieldsFunc(remote, func(character rune) bool { return character == '/' || character == ':' })
	if len(parts) < 3 {
		return ""
	}
	return strings.Join(parts[len(parts)-2:], "/")
}
