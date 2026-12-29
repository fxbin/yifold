package workflow

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestB117ApprovalWaitDefinitionRoundtrip(t *testing.T) {
	d := b115OrdinaryDefinition(t)
	d.Nodes[0].CapabilityProfile = CapabilityProfileFileEditOnly
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	original, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(original, []byte(`"approval_wait_seconds"`)) {
		t.Fatal("old optional field changed")
	}
	inject := func(d Definition, seconds uint64) Definition {
		raw, e := json.Marshal(d)
		if e != nil {
			t.Fatal(e)
		}
		var m map[string]json.RawMessage
		if e = json.Unmarshal(raw, &m); e != nil {
			t.Fatal(e)
		}
		m["approval_wait_seconds"], e = json.Marshal(seconds)
		if e != nil {
			t.Fatal(e)
		}
		raw, e = json.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		var got Definition
		if e = json.Unmarshal(raw, &got); e != nil {
			t.Fatal(e)
		}
		return got
	}
	next := inject(d, 86400)
	if err := next.Validate(); err != nil {
		t.Fatal(err)
	}
	content, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte(`"approval_wait_seconds":86400`)) || bytes.Equal(content, original) {
		t.Fatal("wait cap was not frozen")
	}
	if got := inject(d, 86401); got.Validate() == nil {
		t.Fatal("excessive wait cap accepted")
	}
	ordinary := b115OrdinaryDefinition(t)
	if got := inject(ordinary, 1); got.Validate() == nil {
		t.Fatal("ordinary plan silently accepted extended wait")
	}
	if got := inject(d, 0); got.Validate() != nil {
		t.Fatal("legacy zero changed")
	}
}
