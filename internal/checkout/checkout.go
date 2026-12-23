package checkout

import (
	"os/exec"
	"path/filepath"
	"strings"
)

type Checkout struct {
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
	return Checkout{Repository: repository, Branch: git(directory, "branch", "--show-current")}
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
