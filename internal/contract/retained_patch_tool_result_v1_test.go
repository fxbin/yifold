package contract

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestRetainedPatchB210bPrivateToolResultWire(t *testing.T) {
	plain := ToolSuccess(map[string]string{"path": "src/a.txt", "before_hash": "before", "after_hash": "after"}, "synthetic", 1, "after", false)
	old, e := json.Marshal(plain)
	if e != nil {
		t.Fatal(e)
	}
	private := plain
	private.RetainedPatchDispositionV1 = &RetainedPatchDispositionV1{Version: 1, Disposition: "retained_unresolved", PatchPath: "synthetic-private-marker"}
	actual, e := json.Marshal(private)
	if e != nil || !bytes.Equal(old, actual) || bytes.Contains(actual, []byte("synthetic-private-marker")) {
		t.Fatal("private physical observation escaped ordinary ToolResult", e)
	}
	redacted, e := EncodeRedactedJSON(private)
	oldRedacted, oe := EncodeRedactedJSON(plain)
	if e != nil || oe != nil || !bytes.Equal(redacted, oldRedacted) {
		t.Fatal("redacted legacy wire changed", e, oe)
	}
	for _, raw := range []string{`{"ok":true,"code":"ok","retained_patch_disposition_v1":{"version":1,"disposition":"retained_unresolved"}}`, `{"ok":true,"code":"ok","RetainedPatchDispositionV1":{"version":1}}`, `{"ok":true,"code":"ok","data":{"retained_patch_disposition_v1":{"version":1}}}`} {
		var decoded ToolResult
		if e = json.Unmarshal([]byte(raw), &decoded); e != nil || decoded.RetainedPatchDispositionV1 != nil {
			t.Fatal("model JSON initialized host private evidence", e)
		}
	}
}
