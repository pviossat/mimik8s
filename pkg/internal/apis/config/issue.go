package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
)

// Issue is an error or a warning about a manifest.
type Issue struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Path    string `json:"path,omitempty"` // path of the field, such as spec.containers[0].name
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func (i Issue) String() string {
	var b strings.Builder
	if i.File != "" {
		b.WriteString(i.File)
		if i.Line > 0 {
			fmt.Fprintf(&b, ":%d", i.Line)
		}
		b.WriteString(": ")
	}
	if i.Kind != "" {
		b.WriteString(i.Kind + ": ")
	}
	if i.Path != "" {
		b.WriteString(i.Path + ": ")
	}
	b.WriteString(i.Message)
	if i.Hint != "" {
		b.WriteString(" (" + i.Hint + ")")
	}
	return b.String()
}

type Issues []Issue

func (issues Issues) Error() string {
	out := make([]string, len(issues))
	for i, issue := range issues {
		out[i] = issue.String()
	}
	return strings.Join(out, "; ")
}

func (issues *Issues) add(path, format string, args ...any) {
	*issues = append(*issues, Issue{Path: path, Message: fmt.Sprintf(format, args...)})
}

var yamlLine = regexp.MustCompile(`\bline (\d+): `)

// yamlIssue converts a YAML parser error to an Issue. It extracts the line
// number from the error text, if there is one.
func yamlIssue(err error) Issue {
	msg := strings.TrimPrefix(err.Error(), "error converting YAML to JSON: ")
	issue := Issue{Message: msg}
	if m := yamlLine.FindStringSubmatch(msg); m != nil {
		issue.Line, _ = strconv.Atoi(m[1])
		issue.Message = strings.Replace(msg, m[0], "", 1)
	}
	return issue
}

// Line returns the line number of a field in a YAML document. If the field is
// absent, it returns the line number of its closest existing parent. It returns
// 0 if the document cannot be parsed.
func Line(doc []byte, path string) int {
	var root yamlv3.Node
	if yamlv3.Unmarshal(doc, &root) != nil || len(root.Content) == 0 {
		return 0
	}
	best, line := -1, 0
	var visit func(n *yamlv3.Node, at string, atLine int)
	visit = func(n *yamlv3.Node, at string, atLine int) {
		rest, ok := strings.CutPrefix(path, at)
		if !ok || (at != "" && rest != "" && rest[0] != '.' && rest[0] != '[') {
			return
		}
		if len(at) > best {
			best, line = len(at), atLine
		}
		switch n.Kind {
		case yamlv3.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				visit(n.Content[i+1], join(at, n.Content[i].Value), n.Content[i].Line)
			}
		case yamlv3.SequenceNode:
			for i, e := range n.Content {
				visit(e, fmt.Sprintf("%s[%d]", at, i), e.Line)
			}
		}
	}
	visit(root.Content[0], "", root.Content[0].Line)
	return line
}

func join(path, field string) string {
	if path == "" {
		return field
	}
	return path + "." + field
}
