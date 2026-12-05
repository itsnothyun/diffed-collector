package collect

import (
	"regexp"
	"strings"
)

// aiTool mirrors one row of web/app/Wrapped/AiCoAuthors.php. The collector only sees
// Co-authored-by trailers (a name and an email), so the login pattern is kept for the
// parity test but never used here. Only the key ever leaves the machine.
type aiTool struct {
	Key   string
	Email string
	Name  string
	Login string // "" when the PHP table has null
}

// aiTools must match AiCoAuthors::TOOLS exactly, in the same order (TestAIToolsMatchServer checks it).
var aiTools = []aiTool{
	{"claude", `@anthropic\.com$`, `^claude\s+(code|opus|sonnet|haiku|\d)`, `^claude(\[bot\]|-code)`},
	{"codex", `(^|[.+@])codex|@openai\.com$`, `^(openai\s+)?codex\b|^chatgpt\b`, `codex|^chatgpt`},
	{"copilot", `\+copilot@users\.noreply\.github\.com$|copilot`, `^(github\s+)?copilot\b`, `copilot`},
	{"cursor", `@cursor\.(com|sh)$`, `^cursor(\s+agent)?$`, `^cursor(agent|-agent)?(\[bot\])?$`},
	{"gemini", `gemini`, `\bgemini\b`, `gemini`},
	{"jules", `jules`, `^(google\s+)?jules\b`, `google-labs-jules`},
	{"aider", `@aider\.chat$`, `^aider(\s*\(|$)`, ""},
	{"opencode", `opencode`, `^opencode\b`, `opencode`},
	{"kimi", `moonshot|kimi\.(ai|com)`, `^kimi(\s*(k2|cli|code|-k2))`, `kimi.*\[bot\]|moonshot`},
	{"qwen", `qwen|alibabacloud\.com$`, `\bqwen`, `qwen`},
	{"windsurf", `windsurf|codeium\.com$`, `^(windsurf|cascade|codeium)\b`, `windsurf|codeium`},
	{"devin", `devin\.ai$|cognition`, `^devin\s*(ai|\[bot\])$`, `devin-ai-integration`},
	{"amp", `@ampcode\.com$`, `^amp\s*(agent|code)?$`, ""},
	{"cline", `cline\.(bot|ai)`, `^cline$`, `cline`},
	{"roo", `roocode|roo-code|roomote`, `^roo\s*(code|mote)?$`, `roomote|roo-code`},
	{"deepseek", `deepseek`, `\bdeepseek\b`, `deepseek`},
	{"grok", `@x\.ai$`, `^grok\b`, `grok`},
	{"mistral", `mistral\.ai$`, `^(mistral|devstral|le chat)\b`, `mistral`},
}

type compiledTool struct {
	key         string
	email, name *regexp.Regexp
}

var compiledTools = func() []compiledTool {
	out := make([]compiledTool, len(aiTools))
	for i, t := range aiTools {
		out[i] = compiledTool{t.Key, regexp.MustCompile(t.Email), regexp.MustCompile(t.Name)}
	}
	return out
}()

// AITool returns the tool key for one Co-authored-by identity, or "".
func AITool(name, email string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	email = strings.ToLower(strings.TrimSpace(email))
	for _, t := range compiledTools {
		if (email != "" && t.email.MatchString(email)) || (name != "" && t.name.MatchString(name)) {
			return t.key
		}
	}
	return ""
}

// ParseTrailer splits "Name <email>" into its parts.
func ParseTrailer(v string) (name, email string) {
	v = strings.TrimSpace(v)
	if i := strings.LastIndex(v, "<"); i >= 0 {
		if j := strings.LastIndex(v, ">"); j > i {
			return strings.TrimSpace(v[:i]), strings.TrimSpace(v[i+1 : j])
		}
	}
	if strings.Contains(v, "@") {
		return "", v
	}
	return v, ""
}
