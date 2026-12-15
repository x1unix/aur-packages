package aur

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed pr_template.tmpl
var prTemplate string

var prBodyTemplate = template.Must(template.New("pr_template.tmpl").Parse(prTemplate))

type packageUpdate struct {
	Name       string
	OldVersion string
	NewVersion string
}

func update(ctx context.Context, prBodyPath string) error {
	entries, err := os.ReadDir("packages")
	if err != nil {
		return err
	}
	registry, err := newRegistryClient()
	if err != nil {
		return err
	}
	var updates []packageUpdate
	var problems error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !packageName.MatchString(name) {
			problems = errors.Join(problems, fmt.Errorf("invalid package directory %q", name))
			continue
		}
		updated, err := updatePackage(ctx, registry, name)
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if updated != nil {
			updates = append(updates, *updated)
		}
	}
	if problems != nil {
		return problems
	}
	if prBodyPath != "" {
		body, err := formatPRBody(updates)
		if err != nil {
			return err
		}
		if err := os.WriteFile(prBodyPath, []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

func formatPRBody(updates []packageUpdate) (string, error) {
	var body strings.Builder
	if err := prBodyTemplate.Execute(&body, updates); err != nil {
		return "", err
	}
	return body.String(), nil
}

func updatePackage(ctx context.Context, registry registryClient, name string) (*packageUpdate, error) {
	cfg, err := readSource(name)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join("packages", name)
	buildPath := filepath.Join(dir, "PKGBUILD")
	original, err := os.ReadFile(buildPath)
	if err != nil {
		return nil, err
	}
	build := string(original)
	versionFields, err := parseRecipeVersion(build)
	if err != nil {
		return nil, err
	}
	oldVersion := versionFields.version.value
	upstream, err := cfg.upstream()
	if err != nil {
		return nil, err
	}
	version, err := upstream.latest(ctx, registry)
	if err != nil {
		return nil, err
	}
	newer, err := newerThan(ctx, version, oldVersion)
	if err != nil {
		return nil, err
	}
	if !newer {
		fmt.Printf("%s: current %s, upstream %s\n", name, oldVersion, version)
		return nil, nil
	}

	build = versionFields.replace(build, version)
	newBuild, metadata, err := regenerate(ctx, dir, build, name, version)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(buildPath, newBuild, 0644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, ".SRCINFO"), metadata, 0644); err != nil {
		return nil, errors.Join(err, os.WriteFile(buildPath, original, 0644))
	}
	fmt.Printf("%s: %s -> %s-1\n", name, oldVersion, version)
	return &packageUpdate{
		Name:       name,
		OldVersion: oldVersion,
		NewVersion: version,
	}, nil
}

func regenerate(ctx context.Context, dir, build, name, version string) ([]byte, []byte, error) {
	scratch, err := os.MkdirTemp("", "aur-update-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(scratch)
	work := filepath.Join(scratch, "package")
	if err := os.CopyFS(work, os.DirFS(dir)); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(work, "PKGBUILD")
	if err := os.WriteFile(path, []byte(build), 0644); err != nil {
		return nil, nil, err
	}
	// Each update gets an empty source cache, including for URLs whose filenames stay fixed.
	cache := filepath.Join(scratch, "sources")
	if err := os.Mkdir(cache, 0755); err != nil {
		return nil, nil, err
	}
	env := append(os.Environ(), "SRCDEST="+cache)
	// The registry token is only needed for API requests, never by package recipes.
	for i, entry := range env {
		if strings.HasPrefix(entry, "GH_TOKEN=") {
			env = append(env[:i], env[i+1:]...)
			break
		}
	}
	if _, err := command(ctx, work, env, "updpkgsums"); err != nil {
		return nil, nil, err
	}
	info, err := command(ctx, work, env, "makepkg", "--printsrcinfo")
	if err != nil {
		return nil, nil, err
	}
	if metadataField(info, "pkgbase") != name || metadataField(info, "pkgver") != version || metadataField(info, "pkgrel") != "1" {
		return nil, nil, errors.New("makepkg emitted unexpected package base, version, or release")
	}
	result, err := os.ReadFile(path)
	return result, info, err
}

func metadataField(info []byte, key string) string {
	for line := range strings.Lines(string(info)) {
		left, value, found := strings.Cut(strings.TrimSpace(line), " = ")
		if found && left == key {
			return value
		}
	}
	return ""
}
