package architecture_test

import (
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath                = "llm-wiki"
	internalPolicyHeader      = "| 包 | 允许依赖 |"
	thirdPartyPolicyHeader    = "| 第三方包 | 允许导入的包 |"
	policyNoDependenciesValue = "无"
)

var policyCellPattern = regexp.MustCompile("^`([^`]+)`$")

type policyRow struct {
	subject string
	items   []string
}

func TestAgentInstructionTopology(t *testing.T) {
	root := repositoryRoot(t)
	want := []string{
		"AGENTS.md",
		"resources/vault-templates/personal/AGENTS.md",
	}

	var got []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if !entry.IsDir() && entry.Name() == "AGENTS.md" {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("AGENTS.md topology mismatch\n got: %v\nwant: %v", got, want)
	}
}

func TestProductionRepositoryDependencies(t *testing.T) {
	root := repositoryRoot(t)
	packages := productionPackages(t, root)
	resolve := packageResolver(t, packages)

	allowed := make(map[string][]string)
	for _, row := range readPolicyTable(t, root, internalPolicyHeader) {
		packagePath := modulePath + "/" + row.subject
		if _, ok := packages[packagePath]; !ok {
			t.Errorf("AGENTS.md dependency policy lists missing production package %q", row.subject)
			continue
		}
		allowed[packagePath] = []string{}
		for _, name := range row.items {
			allowed[packagePath] = append(allowed[packagePath], resolve(name))
		}
	}

	for _, packagePath := range slices.Sorted(maps.Keys(packages)) {
		permitted, ok := allowed[packagePath]
		if !ok {
			t.Errorf("production package %q is missing from the AGENTS.md dependency policy", packagePath)
			continue
		}
		for _, imported := range packages[packagePath] {
			if strings.HasPrefix(imported, modulePath+"/") && !slices.Contains(permitted, imported) {
				t.Errorf("%s imports disallowed repository package %s", packagePath, imported)
			}
		}
	}
}

func TestRestrictedThirdPartyImports(t *testing.T) {
	root := repositoryRoot(t)
	packages := productionPackages(t, root)
	resolve := packageResolver(t, packages)

	for _, row := range readPolicyTable(t, root, thirdPartyPolicyHeader) {
		var permitted []string
		for _, name := range row.items {
			permitted = append(permitted, resolve(name))
		}
		importers := 0
		for _, packagePath := range slices.Sorted(maps.Keys(packages)) {
			if !slices.Contains(packages[packagePath], row.subject) {
				continue
			}
			importers++
			if !slices.Contains(permitted, packagePath) {
				t.Errorf("%s imports restricted third-party package %s", packagePath, row.subject)
			}
		}
		if importers == 0 {
			t.Errorf("AGENTS.md third-party policy lists unused package %s", row.subject)
		}
	}
}

// readPolicyTable parses a two-column dependency table from the repository AGENTS.md.
// Every cell must contain only backticked names separated by "、", or "无" for none.
func readPolicyTable(t *testing.T, root, header string) []policyRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	start := slices.IndexFunc(lines, func(line string) bool { return strings.TrimSpace(line) == header })
	if start < 0 {
		t.Fatalf("AGENTS.md is missing the policy table %q", header)
	}
	if start+1 >= len(lines) || !strings.HasPrefix(strings.TrimSpace(lines[start+1]), "| ---") {
		t.Fatalf("AGENTS.md policy table %q has no separator row", header)
	}

	var rows []policyRow
	seen := make(map[string]bool)
	for _, line := range lines[start+2:] {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			break
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 2 {
			t.Fatalf("AGENTS.md policy row must have two cells: %s", line)
		}
		subject := policyCellPattern.FindStringSubmatch(strings.TrimSpace(cells[0]))
		if subject == nil {
			t.Fatalf("AGENTS.md policy subject must be a single backticked name: %s", line)
		}
		if seen[subject[1]] {
			t.Fatalf("AGENTS.md policy lists %s more than once", subject[1])
		}
		seen[subject[1]] = true

		row := policyRow{subject: subject[1]}
		if value := strings.TrimSpace(cells[1]); value != policyNoDependenciesValue {
			for _, item := range strings.Split(value, "、") {
				match := policyCellPattern.FindStringSubmatch(strings.TrimSpace(item))
				if match == nil {
					t.Fatalf("AGENTS.md policy cell must list only backticked names: %s", line)
				}
				row.items = append(row.items, match[1])
			}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatalf("AGENTS.md policy table %q has no rows", header)
	}
	return rows
}

// packageResolver maps a package name used in AGENTS.md to its full import path.
func packageResolver(t *testing.T, packages map[string][]string) func(string) string {
	t.Helper()
	byName := make(map[string][]string)
	for packagePath := range packages {
		name := path.Base(packagePath)
		byName[name] = append(byName[name], packagePath)
	}
	return func(name string) string {
		t.Helper()
		candidates := byName[name]
		if len(candidates) != 1 {
			t.Errorf("AGENTS.md package name %q must match exactly one production package, got %v", name, candidates)
			return ""
		}
		return candidates[0]
	}
}

func productionPackages(t *testing.T, root string) map[string][]string {
	t.Helper()
	packages := make(map[string][]string)
	for _, base := range []string{"cmd/llm-wiki", "internal", "resources"} {
		start := filepath.Join(root, filepath.FromSlash(base))
		err := filepath.WalkDir(start, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}

			relDir, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			packagePath := modulePath + "/" + filepath.ToSlash(relDir)
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			if _, ok := packages[packagePath]; !ok {
				packages[packagePath] = nil
			}
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if !slices.Contains(packages[packagePath], imported) {
					packages[packagePath] = append(packages[packagePath], imported)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return packages
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve current test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(currentFile), "../.."))
}
