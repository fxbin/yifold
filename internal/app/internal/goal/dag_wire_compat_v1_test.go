package goal

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
)

func TestGoalDAGWireCompatibilityB186a(t *testing.T) {
	p := dagFixture(4)
	p.MaxParallel = 2
	p.Nodes[2].DependsOn = []task.ID{p.Nodes[1].TaskID, p.Nodes[0].TaskID}
	p.Nodes[0], p.Nodes[3] = p.Nodes[3], p.Nodes[0]
	n, e := p.Normalize()
	if e != nil {
		t.Fatal(e)
	}
	raw, e := canonicaljson.Marshal(n)
	if e != nil {
		t.Fatal(e)
	}
	graph, e := p.Digest()
	if e != nil {
		t.Fatal(e)
	}
	if graph != "sha256:3e078bf04aab516290878106d7099231d4213a43ba9daede30ed7224bb6d1e3c" || len(raw) != 4128 || fmt.Sprintf("%x", sha256.Sum256(raw)) != "3249f928e9edb84d1a1bbbeebb545effe10ae0346f07209ad79d59a95c22dfab" {
		t.Fatal("graph bytes/digest drift", graph, len(raw), fmt.Sprintf("%x", sha256.Sum256(raw)))
	}
	// Both old App alias and the new native parser must decode identical canonical data.
	old, e := DecodeGoalDAGPlanV1(raw)
	if e != nil {
		t.Fatal(e)
	}
	native, e := task.DecodeGoalDAGPlanV1(raw)
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range []GoalDAGPlanV1{old, native} {
		b, e := canonicaljson.Marshal(x)
		if e != nil || string(b) != string(raw) {
			t.Fatal("native decoder canonical drift", e)
		}
	}
	digests := []string{"cbc063d930b012b4e5cf353eccc6061559e1fc9625cb9206a67252eeb6f63749", "95a7b3779795b9cea5967bd8c516714c070610f61b7e68213261d67a720e90f4", "a6fae080779f010d993bdf12351a00afdf8a1df016b05b4bbf3375467bcedc09", "7cfd001bf5d9c3ac1f8aab5303a7b6654a8100ae417636118f11712bd2450903"}
	canonical := []string{"9b7f12597288569a01f5a68fc26ee469f1297523a541bfafd5f4bbb7de52662e", "b5febc8519792d7afbc0b18c5c094c0007d09535329dbcea121d64b49415cd7b", "44aadf3ebaf599508b66f5e137a4ef54d08f94c7ffc01848081b22d65897df64", "dfa9859a89951333452cffc462cf57a1911a540a79015390c5dbac90beca3eec"}
	sizes := []int{929, 929, 948, 929}
	for i, node := range n.Nodes {
		d, e := node.Digest()
		if e != nil {
			t.Fatal(e)
		}
		raw, e := canonicaljson.Marshal(node)
		if e != nil {
			t.Fatal(e)
		}
		if d != "sha256:"+digests[i] || len(raw) != sizes[i] || fmt.Sprintf("%x", sha256.Sum256(raw)) != canonical[i] {
			t.Fatal("node bytes/digest drift", node.TaskID, d, len(raw))
		}
	}
	ids := []string{"A", "a" + strings.Repeat("Z", 127), "a" + strings.Repeat("Z", 128), "_bad", "A\nB", "汉语", "sk-" + strings.Repeat("A", 48), "ghp_" + strings.Repeat("A", 36), "plan-good_123"}
	for i, id := range ids {
		q := dagFixture(1)
		q.Nodes[0].Definition.ID = id
		err := q.Validate()
		expected := []bool{true, true, false, false, false, false, false, true, true}
		if (err == nil) != expected[i] || (!expected[i] && fmt.Sprint(err) != "task revision or assignment conflict: goal DAG: invalid or duplicate node/criterion") {
			t.Fatal("definition identifier policy drift", i, err)
		}
	}
}
