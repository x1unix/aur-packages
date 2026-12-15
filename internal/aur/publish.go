package aur

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

const (
	zeroSHA               = "0000000000000000000000000000000000000000"
	defaultAURURLTemplate = "ssh://aur@aur.archlinux.org/%s.git"
)

func aurURL(name string) (string, error) {
	template := os.Getenv("AUR_GIT_URL_TEMPLATE")
	if template == "" {
		template = defaultAURURLTemplate
	}
	if strings.Count(template, "%s") != 1 {
		return "", errors.New("AUR_GIT_URL_TEMPLATE must contain one %s placeholder for the package name")
	}
	return strings.Replace(template, "%s", name, 1), nil
}

func publish(ctx context.Context, explicit, before, after string, dryRun bool) error {
	if explicit != "" {
		if before != "" || after != "" {
			return errors.New("use --packages or --before and --after")
		}
	} else if !commitSHA.MatchString(before) || !commitSHA.MatchString(after) || after == zeroSHA {
		return errors.New("supply package names or two full commit SHAs")
	}

	var names []string
	automatic := explicit == ""
	if automatic {
		var err error
		if before == zeroSHA {
			// Compare against Git's empty tree for the first push to a branch.
			hash, err := command(ctx, "", nil, "git", "hash-object", "-t", "tree", "/dev/null")
			if err != nil {
				return err
			}
			before = strings.TrimSpace(string(hash))
		}
		names, err = changedPackages(ctx, before, after)
		if err != nil {
			return err
		}
	} else {
		names = strings.FieldsFunc(explicit, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		if len(names) == 0 {
			return errors.New("at least one package name is required")
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)

	var problems []error
	for _, name := range names {
		if !packageName.MatchString(name) {
			problems = append(problems, fmt.Errorf("invalid package name %q", name))
			continue
		}
		dir := filepath.Join("packages", name)
		if automatic {
			_, err := os.Stat(dir)
			if os.IsNotExist(err) {
				fmt.Printf("%s: removed from GitHub; leaving the AUR repository intact\n", name)
				continue
			}
			if err != nil {
				problems = append(problems, err)
				continue
			}
		}
		cfg, err := readSource(name)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", name, err))
			continue
		}
		remote, err := aurURL(cfg.AURPackage)
		if err != nil {
			return err
		}
		if dryRun {
			fmt.Printf("%s -> %s\n", name, remote)
		} else if err := publishPackage(ctx, dir, name, remote, before); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(problems...)
}

func changedPackages(ctx context.Context, before, after string) ([]string, error) {
	output, err := command(ctx, "", nil, "git", "diff", "--name-only", "--no-renames", "-z", before, after, "--", "packages/")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, path := range nulPaths(output) {
		name, _, found := strings.Cut(strings.TrimPrefix(path, "packages/"), "/")
		if found {
			names = append(names, name)
		}
	}
	return names, nil
}

func publishPackage(ctx context.Context, dir, name, remote, before string) error {
	prefix := filepath.ToSlash(dir) + "/"
	files, err := command(ctx, "", nil, "git", "ls-files", "-z", "--", prefix)
	if err != nil {
		return err
	}
	paths := packageFiles(files, prefix)
	if !slices.Contains(paths, "PKGBUILD") || !slices.Contains(paths, ".SRCINFO") {
		return errors.New("PKGBUILD and .SRCINFO must both be tracked")
	}
	info, err := os.ReadFile(filepath.Join(dir, ".SRCINFO"))
	if err != nil {
		return err
	}
	version, release := metadataField(info, "pkgver"), metadataField(info, "pkgrel")
	if metadataField(info, "pkgbase") != name || version == "" || release == "" {
		return errors.New(".SRCINFO must match the directory's package base and include pkgver and pkgrel")
	}

	var removed []string
	if before != "" {
		old, err := command(ctx, "", nil, "git", "ls-tree", "-r", "--name-only", "-z", before, "--", prefix)
		if err != nil {
			return err
		}
		for _, path := range packageFiles(old, prefix) {
			if !slices.Contains(paths, path) {
				removed = append(removed, path)
			}
		}
	}

	workTree, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	clone, err := os.MkdirTemp("", "aur-publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(clone)
	if _, err := command(ctx, "", nil, "git", "-c", "init.defaultBranch=master", "clone", "--no-checkout", "--", remote, clone); err != nil {
		return err
	}
	branch, err := command(ctx, clone, nil, "git", "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(branch)) != "master" {
		return errors.New("AUR remote must use master")
	}
	// Use the GitHub package directory as the work tree. Seed the index with
	// AUR's tree so files maintained only on AUR are preserved.
	head, err := command(ctx, clone, nil, "git", "rev-parse", "--verify", "--quiet", "HEAD")
	if err == nil {
		if _, err := command(ctx, clone, nil, "git", "read-tree", strings.TrimSpace(string(head))); err != nil {
			return err
		}
	} else if !exitCode(err, 1) {
		return err
	}

	gitArgs := []string{"--literal-pathspecs", "--work-tree=" + workTree}
	if len(removed) > 0 {
		args := append(slices.Clone(gitArgs), "update-index", "--force-remove", "--")
		if _, err := command(ctx, clone, nil, "git", append(args, removed...)...); err != nil {
			return err
		}
	}
	args := append(slices.Clone(gitArgs), "add", "--force", "--")
	if _, err := command(ctx, clone, nil, "git", append(args, paths...)...); err != nil {
		return err
	}
	// Commit from the seeded index so only explicit additions and removals apply.
	if _, err := command(ctx, clone, nil, "git", "diff", "--cached", "--quiet"); err == nil {
		fmt.Printf("%s: already up to date on AUR\n", name)
		return nil
	} else if !exitCode(err, 1) {
		return err
	}
	message := "release: v" + version + "-" + release
	if _, err := command(ctx, clone, nil, "git", "commit", "-m", message); err != nil {
		return err
	}
	if _, err := command(ctx, clone, nil, "git", "push", "origin", "HEAD:refs/heads/master"); err != nil {
		return err
	}
	fmt.Printf("%s: published %s-%s\n", name, version, release)
	return nil
}

func nulPaths(output []byte) []string {
	if len(output) == 0 {
		return nil
	}
	return strings.Split(string(bytes.TrimSuffix(output, []byte{0})), "\x00")
}

func packageFiles(output []byte, prefix string) []string {
	var files []string
	for _, path := range nulPaths(output) {
		file, ok := strings.CutPrefix(path, prefix)
		if ok && file != "source.json" {
			files = append(files, file)
		}
	}
	return files
}

func exitCode(err error, code int) bool {
	var exited *exec.ExitError
	return errors.As(err, &exited) && exited.ExitCode() == code
}
