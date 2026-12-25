package ci

type Client struct {
	Repository, GitHubToken string
	CI                      CIConfig
}
