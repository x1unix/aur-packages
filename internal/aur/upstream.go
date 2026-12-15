package aur

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
)

var (
	npmName    = regexp.MustCompile(`^(?:@[a-z0-9_.-]+/)?[a-z0-9_.-]+$`)
	githubRepo = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$`)
	pkgVersion = regexp.MustCompile(`^[0-9][A-Za-z0-9._+]*$`)
	stableTag  = regexp.MustCompile(`^v?([0-9]+(?:\.[0-9]+)*)$`)
)

type upstreamSource interface {
	latest(ctx context.Context, registry registryClient) (string, error)
}

type registryClient struct {
	http   *http.Client
	github *github.Client
	npm    string
}

func newRegistryClient() (registryClient, error) {
	httpClient := &http.Client{Timeout: 30 * time.Second}
	options := []github.ClientOptionsFunc{github.WithHTTPClient(httpClient)}
	if token := os.Getenv("GH_TOKEN"); token != "" {
		options = append(options, github.WithAuthToken(token))
	}
	githubClient, err := github.NewClient(options...)
	if err != nil {
		return registryClient{}, err
	}
	return registryClient{
		http:   httpClient,
		github: githubClient,
		npm:    "https://registry.npmjs.org",
	}, nil
}

func (r registryClient) npmMetadata(ctx context.Context, endpoint string, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}

	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %s", endpoint, resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(result); err != nil {
		return fmt.Errorf("decode %s: %w", endpoint, err)
	}
	return nil
}

type npmSource struct {
	Package string `json:"package"`
}

func (s npmSource) latest(ctx context.Context, registry registryClient) (string, error) {
	if !npmName.MatchString(s.Package) {
		return "", fmt.Errorf("npm requires a valid package name")
	}
	var release struct{ Version string }
	if err := registry.npmMetadata(ctx, registry.npm+"/"+url.PathEscape(s.Package)+"/latest", &release); err != nil {
		return "", err
	}
	if !pkgVersion.MatchString(release.Version) {
		return "", fmt.Errorf("npm latest version %q is not a supported pkgver", release.Version)
	}
	return release.Version, nil
}

type gitHubSource struct {
	Repository string `json:"repository"`
	TagPattern string `json:"tag_pattern"`
}

func (s gitHubSource) tagRegexp() (*regexp.Regexp, error) {
	if !githubRepo.MatchString(s.Repository) {
		return nil, fmt.Errorf("GitHub sources require a repository in owner/name form")
	}
	if s.TagPattern == "" {
		return stableTag, nil
	}
	pattern, err := regexp.Compile(s.TagPattern)
	if err != nil || pattern.NumSubexp() != 1 {
		return nil, fmt.Errorf("tag_pattern must be a Go regexp with one version capture")
	}
	return pattern, nil
}

type gitHubReleaseSource gitHubSource

func (s gitHubReleaseSource) latest(ctx context.Context, registry registryClient) (string, error) {
	pattern, err := gitHubSource(s).tagRegexp()
	if err != nil {
		return "", err
	}
	owner, repo, _ := strings.Cut(s.Repository, "/")
	release, _, err := registry.github.Repositories.GetLatestRelease(ctx, owner, repo)
	if err != nil {
		return "", err
	}
	return versionFromTag(pattern, release.GetTagName())
}

type gitHubTagSource gitHubSource

func (s gitHubTagSource) latest(ctx context.Context, registry registryClient) (string, error) {
	pattern, err := gitHubSource(s).tagRegexp()
	if err != nil {
		return "", err
	}
	owner, repo, _ := strings.Cut(s.Repository, "/")
	options := &github.ListOptions{PerPage: 100}
	var latest string
	for {
		tags, response, err := registry.github.Repositories.ListTags(ctx, owner, repo, options)
		if err != nil {
			return "", err
		}
		for _, tag := range tags {
			name := tag.GetName()
			if !pattern.MatchString(name) {
				continue
			}
			version, err := versionFromTag(pattern, name)
			if err != nil {
				return "", err
			}
			if latest == "" {
				latest = version
				continue
			}
			newer, err := newerThan(ctx, version, latest)
			if err != nil {
				return "", err
			}
			if newer {
				latest = version
			}
		}
		if response.NextPage == 0 {
			break
		}
		options.Page = response.NextPage
	}
	if latest == "" {
		return "", fmt.Errorf("no tags in %s match %s", s.Repository, pattern)
	}
	return latest, nil
}

func versionFromTag(pattern *regexp.Regexp, tag string) (string, error) {
	match := pattern.FindStringSubmatch(tag)
	if match == nil || !pkgVersion.MatchString(match[1]) {
		return "", fmt.Errorf("tag %q does not yield a supported pkgver with %s", tag, pattern)
	}
	return match[1], nil
}

func newerThan(ctx context.Context, candidate, current string) (bool, error) {
	output, err := command(ctx, "", nil, "vercmp", candidate, current)
	return strings.TrimSpace(string(output)) == "1", err
}
