package collect

import (
	"path"
	"strings"
)

// Languages by file extension, named as GitHub names them so they merge with the GitHub data.
// Only the language name leaves the machine, never the path.
var extLang = map[string]string{
	".go": "Go", ".rs": "Rust", ".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".cxx": "C++", ".hpp": "C++", ".hh": "C++",
	".cs": "C#", ".fs": "F#", ".java": "Java", ".kt": "Kotlin", ".kts": "Kotlin", ".scala": "Scala", ".groovy": "Groovy", ".clj": "Clojure",
	".js": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".jsx": "JavaScript", ".ts": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript", ".tsx": "TypeScript",
	".vue": "Vue", ".svelte": "Svelte", ".astro": "Astro", ".html": "HTML", ".htm": "HTML", ".css": "CSS", ".scss": "SCSS", ".sass": "Sass", ".less": "Less",
	".py": "Python", ".pyi": "Python", ".ipynb": "Jupyter Notebook", ".rb": "Ruby", ".erb": "HTML+ERB", ".php": "PHP", ".pl": "Perl", ".pm": "Perl", ".lua": "Lua",
	".swift": "Swift", ".m": "Objective-C", ".mm": "Objective-C++", ".dart": "Dart", ".ex": "Elixir", ".exs": "Elixir", ".erl": "Erlang", ".hs": "Haskell",
	".ml": "OCaml", ".elm": "Elm", ".zig": "Zig", ".nim": "Nim", ".jl": "Julia", ".r": "R", ".sql": "SQL", ".sh": "Shell", ".bash": "Shell", ".zsh": "Shell",
	".ps1": "PowerShell", ".psm1": "PowerShell", ".bat": "Batchfile", ".cmd": "Batchfile", ".tf": "HCL", ".hcl": "HCL", ".nix": "Nix",
	".sol": "Solidity", ".gd": "GDScript", ".glsl": "GLSL", ".hlsl": "HLSL", ".wgsl": "WGSL", ".cu": "Cuda", ".v": "V", ".vb": "Visual Basic .NET",
	".md": "Markdown", ".mdx": "MDX", ".tex": "TeX", ".blade.php": "Blade", ".twig": "Twig", ".proto": "Protocol Buffers", ".graphql": "GraphQL",
	".yml": "YAML", ".yaml": "YAML", ".toml": "TOML", ".json": "JSON", ".xml": "XML", ".gradle": "Gradle", ".cmake": "CMake",
}

var nameLang = map[string]string{
	"dockerfile": "Dockerfile", "makefile": "Makefile", "gnumakefile": "Makefile", "cmakelists.txt": "CMake",
	"rakefile": "Ruby", "gemfile": "Ruby", "justfile": "Just", "jenkinsfile": "Groovy",
}

// Generated or vendored files: their lines are left out of every total (the files still count as changed).
var skipNames = map[string]bool{
	"package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "bun.lockb": true, "bun.lock": true,
	"composer.lock": true, "cargo.lock": true, "go.sum": true, "gemfile.lock": true, "poetry.lock": true,
	"pipfile.lock": true, "uv.lock": true, "podfile.lock": true, "pubspec.lock": true, "mix.lock": true, "flake.lock": true,
}

var skipDirs = []string{"node_modules/", "vendor/", "third_party/", "dist/", "build/", ".next/", "bower_components/", "pods/", "__generated__/"}

// Language returns the language for a path, or "" when unknown.
func Language(p string) string {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(p)
	if l, ok := nameLang[base]; ok {
		return l
	}
	if strings.HasPrefix(base, "dockerfile.") {
		return "Dockerfile"
	}
	if strings.HasSuffix(base, ".blade.php") {
		return "Blade"
	}
	return extLang[path.Ext(base)]
}

// Generated reports whether a path's lines should be left out (lockfiles, vendored and built code).
func Generated(p string) bool {
	p = strings.ToLower(strings.ReplaceAll(p, "\\", "/"))
	base := path.Base(p)
	if skipNames[base] || strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".min.css") || strings.HasSuffix(base, ".map") {
		return true
	}
	for _, d := range skipDirs {
		if strings.HasPrefix(p, d) || strings.Contains(p, "/"+d) {
			return true
		}
	}
	return false
}

// RenamedPath resolves numstat's rename forms ("a => b", "dir/{a => b}/f") to the new path.
func RenamedPath(p string) string {
	if i := strings.Index(p, "{"); i >= 0 {
		if j := strings.Index(p[i:], "}"); j > 0 {
			inner := p[i+1 : i+j]
			if k := strings.Index(inner, " => "); k >= 0 {
				np := p[:i] + inner[k+4:] + p[i+j+1:]
				return strings.ReplaceAll(np, "//", "/")
			}
		}
	}
	if k := strings.Index(p, " => "); k >= 0 {
		return p[k+4:]
	}
	return p
}
