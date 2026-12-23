package mcp

import (
	"regexp"
	"strings"
)

const masked = "[masked]"

const sensitive = `(?:passw(?:or)?d|passphrase|pwd|secret|token|api[-_.]?key|access[-_.]?key|private[-_.]?key|account[-_.]?key|client[-_.]?key|conn(?:ection)?[-_.]?str(?:ing)?|credential|dsn)`

var (
	urlCredRE = regexp.MustCompile(`(://)[^/\s"'@]*:[^\s"']*@`)
	// The rest of the line goes too: a value may hold spaces.
	pairRE = regexp.MustCompile(`(?i)([\w./-]*` + sensitive + `[\w./-]*["']?\s*[:=]\s*)(\S.*)$`)
	flagRE = regexp.MustCompile(`(?i)(--?[\w-]*` + sensitive + `[\w-]*\s+)(\S+)`)
	// An env entry: "- name: DB_PASSWORD", with its value on the next line.
	nameRE  = regexp.MustCompile(`(?i)\bname:\s*["']?[\w./-]*` + sensitive)
	valueRE = regexp.MustCompile(`^([-+ ]?\s*(?:- )?value:\s*)(\S.*)$`)
	blockRE = regexp.MustCompile(`^[|>][-+0-9]*$`)
	pemRE   = regexp.MustCompile(`-----(BEGIN|END) [A-Z ]*PRIVATE KEY`)
)

// maskText masks each line of a message.
func maskText(s string) string { return strings.Join(maskLines(strings.Split(s, "\n")), "\n") }

// maskLines hides what looks like a credential in diff lines. helm-diff already suppresses Kubernetes
// Secrets; this is for passwords written straight into a ConfigMap or an env value. It goes by names and
// well-known shapes, so it is a best effort and not a guarantee.
func maskLines(lines []string) []string {
	out := make([]string, len(lines))
	envValue, pem, block := false, false, -1
	for i, line := range lines {
		indent, text := diffIndent(line)
		if block >= 0 {
			if text == "" || indent > block {
				out[i] = keepMark(line, indent, text)
				continue
			}
			block = -1
		}
		if m := pemRE.FindStringSubmatch(line); m != nil {
			pem = m[1] == "BEGIN" && !strings.Contains(line, "-----END ")
			out[i] = keepMark(line, indent, text)
			continue
		}
		if pem {
			out[i] = keepMark(line, indent, text)
			continue
		}
		value := ""
		if m := valueRE.FindStringSubmatch(line); envValue && m != nil {
			value, line = m[2], m[1]+masked
		} else {
			// Both the old and the new value of a changed entry follow its name.
			envValue = nameRE.MatchString(line)
			line = urlCredRE.ReplaceAllString(line, "${1}"+masked+"@")
			if m := pairRE.FindStringSubmatchIndex(line); m != nil {
				value, line = line[m[4]:m[5]], line[:m[4]]+masked
			} else {
				line = flagRE.ReplaceAllString(line, "${1}"+masked)
			}
		}
		if blockRE.MatchString(strings.TrimSpace(value)) {
			block = indent
		}
		out[i] = line
	}
	return out
}

// diffIndent is the indentation of a line behind its diff mark, and the text after it.
func diffIndent(line string) (int, string) {
	if line != "" && strings.ContainsRune("+-", rune(line[0])) {
		line = " " + line[1:]
	}
	text := strings.TrimLeft(line, " \t")
	return len(line) - len(text), text
}

func keepMark(line string, indent int, text string) string {
	if text == "" {
		return line
	}
	return line[:indent] + masked
}
