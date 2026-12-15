package aur

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var packageName = regexp.MustCompile(`^[a-z0-9_+][a-z0-9_.+-]*$`)

type source struct {
	AURPackage    string               `json:"aur_package"`
	NPM           *npmSource           `json:"npm"`
	GitHubRelease *gitHubReleaseSource `json:"github_release"`
	GitHubTag     *gitHubTagSource     `json:"github_tag"`
}

func (s source) upstream() (upstreamSource, error) {
	var configured []upstreamSource
	if s.NPM != nil {
		configured = append(configured, s.NPM)
	}
	if s.GitHubRelease != nil {
		configured = append(configured, s.GitHubRelease)
	}
	if s.GitHubTag != nil {
		configured = append(configured, s.GitHubTag)
	}
	if len(configured) != 1 {
		return nil, errors.New("source.json must configure exactly one of npm, github_release, or github_tag")
	}
	return configured[0], nil
}

func readSource(name string) (source, error) {
	var cfg source
	data, err := os.ReadFile(filepath.Join("packages", name, "source.json"))
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	if cfg.AURPackage != name {
		return cfg, fmt.Errorf("aur_package must match the directory name %q", name)
	}
	return cfg, nil
}
