package ci

type CIDraft struct {
	Revision, Repository, GitHubToken string
	CI                                CIConfig
}
