package aur

import (
	"fmt"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type recipeVersion struct {
	version recipeLiteral
	release recipeLiteral
}

func (v recipeVersion) replace(build, version string) string {
	// Edit the later value first so the earlier offsets remain valid.
	if v.version.start < v.release.start {
		return v.version.replace(v.release.replace(build, "1"), version)
	}
	return v.release.replace(v.version.replace(build, version), "1")
}

type recipeLiteral struct {
	value      string
	start, end int
}

func (l recipeLiteral) replace(build, value string) string {
	return build[:l.start] + value + build[l.end:]
}

func parseRecipeVersion(build string) (recipeVersion, error) {
	var fields recipeVersion
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(build), "PKGBUILD")
	if err != nil {
		return fields, err
	}

	targets := map[string]*recipeLiteral{"pkgver": &fields.version, "pkgrel": &fields.release}
	for _, stmt := range file.Stmts {
		call, ok := stmt.Cmd.(*syntax.CallExpr)
		if !ok || len(call.Args) != 0 {
			continue
		}
		for _, assign := range call.Assigns {
			key := assign.Name.Value
			target, tracked := targets[key]
			if !tracked {
				continue
			}
			if target.value != "" || assign.Append || assign.Index != nil || assign.Value == nil {
				return fields, fmt.Errorf("PKGBUILD must have exactly one literal %s assignment", key)
			}
			start, end := int(assign.Value.Pos().Offset()), int(assign.Value.End().Offset())
			// Replace only the value bytes, retaining any enclosing quotes.
			if end-start >= 2 && (build[start] == '\'' || build[start] == '"') && build[end-1] == build[start] {
				start++
				end--
			}
			value := build[start:end]
			if !pkgVersion.MatchString(value) {
				return fields, fmt.Errorf("PKGBUILD must have a literal %s value", key)
			}
			*target = recipeLiteral{value: value, start: start, end: end}
		}
	}
	if fields.version.value == "" || fields.release.value == "" {
		return fields, fmt.Errorf("PKGBUILD must assign pkgver and pkgrel at the top level")
	}
	return fields, nil
}
