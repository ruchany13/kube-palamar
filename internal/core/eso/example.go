package eso

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// An app's secret name is explained with an example: the name is cut at its dashes, and every piece gets a role.
// The template follows from that.

// What a piece of an example name is, besides the fields of a name.
const roleJoin = "join" // belongs to the piece before it: billing-api, or the rest of a key

// Piece is a part of an example name between dashes.
type Piece struct {
	Text string `json:"text"`
	Dash string `json:"dash"` // the dashes before it
	Role string `json:"role"` // app, env, scope, key, join; empty: not chosen
}

// IsEnvWord reports whether s is a usual name of an environment.
func IsEnvWord(s string) bool { return slices.Contains(envWords, s) }

var piecesRE = regexp.MustCompile(`(-*)([^-]+)`)

// Pieces cuts a name at its dashes.
func Pieces(name string) []Piece {
	out := []Piece{}
	for _, m := range piecesRE.FindAllStringSubmatch(name, -1) {
		out = append(out, Piece{Text: m[2], Dash: m[1]})
	}
	return out
}

var envWords = strings.Fields("dev develop development test tst testing qa int uat acc sandbox demo stage staging stg preprod prod prd production live")

// Guess gives the pieces of a name roles when the name looks like an app's secret. envs are the environments
// of the settings. ok is false when nothing says what is what; then no piece has a role.
func Guess(name string, envs []string) ([]Piece, bool) {
	ps := Pieces(name)
	isEnv := func(i int) bool {
		return i < len(ps) && (slices.Contains(envWords, ps[i].Text) || slices.Contains(envs, ps[i].Text))
	}
	set := func(from, to int, role string) { // pieces from..to-1 are one part
		for i := from; i < to; i++ {
			ps[i].Role = roleJoin
		}
		ps[from].Role = role
	}
	var starts []int // of the sections between --
	for i, p := range ps {
		if i == 0 || len(p.Dash) > 1 {
			starts = append(starts, i)
		}
	}
	if len(ps) < 2 || ps[0].Dash != "" {
		return ps, false
	}
	n := len(ps)
	if len(starts) == 1 { // shop-test-DbPassword
		if n < 3 || isEnv(0) == isEnv(1) {
			return ps, false
		}
		ps[0].Role, ps[1].Role = "app", "env"
		if isEnv(0) {
			ps[0].Role, ps[1].Role = "env", "app"
		}
		set(2, n, "key")
		return ps, true
	}
	rest := starts[1:]
	switch first := rest[0]; { // what stands before the first --
	case first == 2 && isEnv(1):
		ps[0].Role, ps[1].Role = "app", "env"
	case first == 2 && isEnv(0):
		ps[0].Role, ps[1].Role = "env", "app"
	default:
		set(0, first, "app")
		if len(rest) > 1 && rest[1] == first+1 && isEnv(first) { // shop--test--…
			ps[first].Role, rest = "env", rest[1:]
		}
	}
	if len(rest) > 1 {
		set(rest[0], rest[1], "scope")
		rest = rest[1:]
	}
	set(rest[0], n, "key")
	return ps, true
}

// GuessApp is Guess for a name of a known app; names are the others of its vault. They tell a service from the
// beginning of a key where only single dashes stand: services come back.
func GuessApp(name, app string, envs, names []string) ([]Piece, bool) {
	ps := Pieces(name)
	isEnv := func(i int) bool {
		return i < len(ps) && (slices.Contains(envWords, ps[i].Text) || slices.Contains(envs, ps[i].Text))
	}
	set := func(from, to int, role string) {
		for i := from; i < to; i++ {
			ps[i].Role = roleJoin
		}
		ps[from].Role = role
	}
	n, at := len(Pieces(app)), 0
	if isEnv(0) && !belongs(name, app) {
		ps[0].Role, at = "env", 1
	}
	if len(ps) < at+n+1 || !belongs(text(ps[at:]), app) {
		return ps, false
	}
	set(at, at+n, "app")
	at += n
	if ps[0].Role != "env" && isEnv(at) && at+1 < len(ps) {
		ps[at].Role = "env"
		at++
	}
	rest := at
	for i := at + 1; i < len(ps); i++ {
		if len(ps[i].Dash) > 1 { // a section of its own before the key
			set(at, i, "scope")
			rest = i
			break
		}
	}
	if rest == at && at+1 < len(ps) {
		seen, all := map[string]bool{}, 0
		for _, other := range names {
			if o := Pieces(other); len(o) > at && text(o[:at]) == text(ps[:at]) {
				seen[o[at].Text] = true
				all++
			}
		}
		if all > 1 && 3*len(seen) <= 2*all {
			ps[at].Role, rest = "scope", at+1
		}
	}
	set(rest, len(ps), "key")
	return ps, true
}

// belongs reports whether a name starts with the app and a dash.
func belongs(name, app string) bool { return strings.HasPrefix(name, app+"-") }

func text(ps []Piece) string {
	out := ""
	for i, p := range ps {
		if i > 0 {
			out += p.Dash
		}
		out += p.Text
	}
	return out
}

// FromExample is the template that reads the pieces the way their roles say: for the names of its app only
// (own), or for those of every app.
func FromExample(ps []Piece, own bool) (string, error) {
	values, t, last := map[string]string{}, "", ""
	for i, p := range ps {
		switch {
		case p.Role == roleJoin && last != "":
			values[last] += p.Dash + p.Text
			continue
		case !slices.Contains(fields, p.Role):
			return "", fmt.Errorf("Choose what %q is.", p.Text)
		case values[p.Role] != "":
			return "", fmt.Errorf("Two parts have the same meaning. If they belong together, choose \"same as before\" for %q.", p.Text)
		case i > 0 && p.Dash == "":
			return "", fmt.Errorf("Choose what %q is.", p.Text)
		}
		t += p.Dash + "{" + p.Role + "}"
		values[p.Role], last = p.Text, p.Role
	}
	if values["app"] == "" || values["key"] == "" {
		return "", fmt.Errorf("Choose which part is the app and which is the key. The environment and the service may be missing.")
	}
	app := ""
	if own {
		if app = Value(ps, "app"); !ScopeRE.MatchString(app) {
			return "", fmt.Errorf("%q has capital letters. kvm knows apps, environments and services in small letters only.", app)
		}
	}
	l, err := compileLayout(t, "", app)
	if err != nil {
		return "", fmt.Errorf("kvm cannot tell where one part ends and the next begins in such names.")
	}
	if !own && !l.has("env") && l.loose() {
		return "", fmt.Errorf("With only single dashes and no environment, every name with a dash would look like an app's.")
	}
	want := parts{values["app"], values["env"], values["scope"], values["key"]}
	if got, ok := match(l.derived, l.build(want)); !ok || got != want {
		for _, f := range fields[:3] {
			if v := want.get(f); v != "" && !l.part[f].MatchString(v) {
				if strings.ToLower(v) != v {
					return "", fmt.Errorf("%q has capital letters. kvm knows apps, environments and services in small letters only.", v)
				}
				return "", fmt.Errorf("%q has a dash, and a single dash also separates it from the next part, so kvm cannot tell where it ends.", v)
			}
		}
		return "", fmt.Errorf("kvm cannot tell where one part ends and the next begins in such names.")
	}
	return t, nil
}

// Value is the text of the part with a role in an example.
func Value(ps []Piece, role string) string {
	out, in := "", false
	for _, p := range ps {
		if p.Role != roleJoin {
			in = p.Role == role
		}
		if in {
			if out != "" {
				out += p.Dash
			}
			out += p.Text
		}
	}
	return out
}
