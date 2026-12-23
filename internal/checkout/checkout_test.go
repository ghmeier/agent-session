package checkout

import "testing"

func TestRepositoryOfReadsTheOwnerAndNameOfARemote(t *testing.T) {
	for remote, repository := range map[string]string{
		"https://github.com/acme/storefront":     "acme/storefront",
		"https://github.com/acme/storefront.git": "acme/storefront",
		"git@github.com:acme/storefront.git":     "acme/storefront",
		"":                                       "",
	} {
		if found := repositoryOf(remote); found != repository {
			t.Errorf("repositoryOf(%q) = %q, want %q", remote, found, repository)
		}
	}
}
