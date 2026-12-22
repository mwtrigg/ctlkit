package output

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStripRawHidesRawAndUnixUnlessRequested(t *testing.T) {
	rows := []map[string]any{{"status": "monitored", "status_raw": "0", "clock": "2026-01-01T00:00:00Z", "clock_unix": "1"}}
	Raw = false
	got := stripRaw(rows)[0]
	if _, ok := got["status_raw"]; ok || got["status"] != "monitored" || got["clock_unix"] != nil {
		t.Fatalf("raw not stripped: %v", got)
	}
	Raw = true
	t.Cleanup(func() { Raw = false })
	if got := stripRaw(rows)[0]; got["status_raw"] != "0" {
		t.Fatalf("raw dropped with --raw: %v", got)
	}
}

func TestDefaultFormatIsJSON(t *testing.T) {
	if DefaultFormat() != FormatJSON {
		t.Fatal("default must be json")
	}
}

func TestPrintableMakesControlCharactersVisible(t *testing.T) {
	if got := Printable("plain text\twith\nnewlines"); got != "plain text\twith\nnewlines" {
		t.Fatalf("clean text must be untouched: %q", got)
	}
	got := Printable("ok\x1b[2K\rhidden\x07")
	for _, c := range []string{"\x1b", "\r", "\x07"} {
		if strings.Contains(got, c) {
			t.Fatalf("control character %q reached the output: %q", c, got)
		}
	}
	if !strings.Contains(got, `\x1b`) || !strings.Contains(got, `\x0d`) {
		t.Fatalf("escapes must be shown: %q", got)
	}
}

func TestPrintableEscapesBidiAndInvisibleCharacters(t *testing.T) {
	for name, in := range map[string]string{
		"right-to-left override": "ok\u202egnp.exe",
		"isolate":                "a\u2066b\u2069",
		"zero-width space":       "pay\u200bpal",
		"zero-width joiner":      "a\u200db",
		"byte order mark":        "\ufeffhost",
		"line separator":         "a\u2028b",
		"left-to-right mark":     "a\u200eb",
	} {
		got := Printable(in)
		if got == in || strings.ContainsAny(got, "\u202e\u2066\u2069\u200b\u200d\ufeff\u2028\u200e") {
			t.Errorf("%s: invisible or reordering characters must be shown as escapes: %q", name, got)
		}
		if !strings.Contains(got, `\u`) {
			t.Errorf("%s: want a visible \\uXXXX escape: %q", name, got)
		}
	}
	if got := Printable("café — ünïcode 日本語 ok"); got != "café — ünïcode 日本語 ok" {
		t.Errorf("ordinary text, accents and other scripts stay as they are: %q", got)
	}
}

// capture runs f with standard output and error redirected and returns what each received.
func capture(t *testing.T, f func()) (string, string) {
	t.Helper()
	rd := func(r *os.File, out *string, done chan struct{}) {
		b, _ := io.ReadAll(r)
		*out = string(b)
		close(done)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	or, ow, _ := os.Pipe()
	er, ew, _ := os.Pipe()
	os.Stdout, os.Stderr = ow, ew
	var so, se string
	d1, d2 := make(chan struct{}), make(chan struct{})
	go rd(or, &so, d1)
	go rd(er, &se, d2)
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	f()
	ow.Close()
	ew.Close()
	<-d1
	<-d2
	return so, se
}

func TestJSONEnvelopeCarriesNotesSummaryAndTruncated(t *testing.T) {
	defer Reset()
	Command = "get things"
	Note("two things share the name %q", "web")
	Summary = map[string]any{"verdict": "ok"}
	Truncated = true
	out, errOut := capture(t, func() {
		if err := Print(FormatJSON, []Column{{Key: "n", Header: "N"}}, []map[string]any{{"n": 1}}); err != nil {
			t.Fatal(err)
		}
	})
	var doc struct {
		Data []map[string]any `json:"data"`
		Meta map[string]any   `json:"meta"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	if doc.Meta["truncated"] != true || doc.Meta["summary"] == nil || len(doc.Meta["notes"].([]any)) != 1 || doc.Meta["command"] != "get things" {
		t.Errorf("meta: %v", doc.Meta)
	}
	if errOut != "" {
		t.Errorf("JSON output must keep notes out of stderr: %q", errOut)
	}
}

func TestNotesGoToStderrInOtherFormats(t *testing.T) {
	defer Reset()
	Note("look here")
	_, errOut := capture(t, func() {
		_ = Print(FormatCSV, []Column{{Key: "n", Header: "N"}}, []map[string]any{{"n": 1}})
	})
	if !strings.Contains(errOut, "note: look here") {
		t.Errorf("stderr: %q", errOut)
	}
}

func TestTableShowsListsOfPlainValuesCommaSeparated(t *testing.T) {
	defer Reset()
	out, _ := capture(t, func() {
		_ = Print(FormatTable, []Column{{Key: "tags", Header: "TAGS"}}, []map[string]any{
			{"tags": []any{"a", "b", 3}}, {"tags": []any{}}, {"tags": []string{"x", "y"}},
		})
	})
	for _, want := range []string{"a,b,3", "x,y"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[a b 3]") {
		t.Errorf("Go list syntax leaked into the table:\n%s", out)
	}
}

func TestExtraKindsNameAToolsOwnExitCodes(t *testing.T) {
	if KindFor(9) != "error" {
		t.Fatal("an unknown code is a plain error")
	}
	ExtraKinds[9] = "still_running"
	defer delete(ExtraKinds, 9)
	if KindFor(9) != "still_running" {
		t.Fatal("a registered kind must be used")
	}
	for code, want := range map[int]string{2: "not_found", 3: "auth", 4: "connection", 5: "usage", 6: "unsupported_version", 7: "unknown_outcome", 8: "permission", 1: "error"} {
		if got := KindFor(code); got != want {
			t.Errorf("KindFor(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestResetClearsEveryPerRunSetting(t *testing.T) {
	Raw, Record, Command, Field, Limit, Total, TotalKnown, Fetched = true, true, "x", "y", 5, 9, true, 4
	Fields, Zone, Summary, Notes, Truncated = []string{"a"}, time.UTC, map[string]any{"a": 1}, []string{"n"}, true
	Reset()
	if Raw || Record || Command != "" || Field != "" || Limit != 0 || Total != 0 || TotalKnown || Fetched != 0 || Fields != nil || Zone != nil || Summary != nil || Notes != nil || Truncated {
		t.Fatal("Reset left something set")
	}
}
