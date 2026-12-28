package mcpclient

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestHistoricalMCPSelection(t *testing.T) {
	d := Definition{SourceDigest: "sha256:" + strings.Repeat("a", 64), OriginalName: "sample", Name: toolAlias("fixture", "sample"), Description: "private fixture text", InputSchemaBase64: base64.StdEncoding.EncodeToString([]byte(`{"type":"object"}`))}
	d.Digest, _ = definitionDigest(d)
	s := Snapshot{Version: catalogVersion, Server: "fixture", Identity: "sha256:" + strings.Repeat("b", 64), Protocol: "fixture-version", Tools: []Definition{d}}
	s.Digest, _ = snapshotDigest(s)
	x := Exposure{Version: catalogVersion, Loaded: []LoadedTool{{Server: s.Server, CatalogDigest: s.Digest, Tool: d}}}
	encode := func(v any) json.RawMessage {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	a, b := encode(s), encode(x)
	got, e := ReadHistoricalSelection(a, b)
	if e != nil || got.Server != s.Server || got.Alias != d.Name || got.CatalogDigest != s.Digest || got.ToolDigest != d.Digest {
		t.Fatal("historical selection not bound", e)
	}
	assertReject := func(label string, aa, bb json.RawMessage) {
		t.Helper()
		if v, e := ReadHistoricalSelection(aa, bb); e == nil || v != (HistoricalSelection{}) {
			t.Fatal(label, "accepted")
		}
	}
	assertReject("duplicate key", json.RawMessage(`{"version":1,`+string(a[1:])), b)
	assertReject("case alias", json.RawMessage(strings.Replace(string(a), `"server":`, `"Server":`, 1)), b)
	assertReject("unknown key", a, json.RawMessage(`{"surprise":true,`+string(b[1:])))
	xx := x
	xx.Loaded = append([]LoadedTool(nil), x.Loaded...)
	xx.Loaded[0].Tool.Description = "different same digest"
	assertReject("false selected definition", a, encode(xx))
	xx.Loaded[0] = x.Loaded[0]
	xx.Loaded[0].CatalogDigest = "sha256:" + strings.Repeat("c", 64)
	assertReject("wrong catalog", a, encode(xx))
	xx.Loaded = append(xx.Loaded, x.Loaded[0])
	assertReject("multi selected", a, encode(xx))
	ss := s
	ss.Tools = append(append([]Definition{}, s.Tools...), d)
	ss.Digest, _ = snapshotDigest(ss)
	xx.Loaded = []LoadedTool{{Server: s.Server, CatalogDigest: ss.Digest, Tool: d}}
	assertReject("duplicate alias", encode(ss), encode(xx))
}
