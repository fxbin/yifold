// [INPUT]: 受限状态目录、协议和 Core 已持久化的模型尝试。
// [OUTPUT]: 单次发送的独占意图、HTTP 响应头状态或未确认结果。
// [POS]: 普通模型传输的本机观测。Run 终态与用量仍由 Journal 给出。

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const modelSendsDir = "model-sends-v1"

// withModelState 对本次装配绑定独立目录，避免并发使用同一 Service 时串写。
func (service Service) withModelState(dir string) Service {
	service.modelStateDir = dir
	return service
}

// modelSendTransport 每个 Journal 尝试仅允许占用一个持久槽。
type modelSendTransport struct {
	stateDir, protocol    string
	next                  http.RoundTripper
	guard                 func(context.Context) error
	personalContextDigest string
	pinnedRoot            *os.Root // 仅专用原尝试借用已核验的私有发送目录；调用者负责关闭。
}

// modelSendIntent 用不可逆摘要关联实际序列化请求，不保存目的地址或请求头。
type modelSendIntent struct {
	Attempt               domain.AttemptID `json:"attempt_id"`
	Run                   domain.RunID     `json:"run_id,omitempty"`
	Protocol              string           `json:"protocol"`
	BodySHA256            string           `json:"body_sha256"`
	Remaining             int              `json:"remaining_output,omitempty"`
	At                    time.Time        `json:"at"`
	PersonalContextDigest string           `json:"personal_context_digest,omitempty"`
}

// modelHTTPObservation 只证明传输层观察到响应头，缺失或零状态不能推断未计费。
type modelHTTPObservation struct {
	Attempt domain.AttemptID `json:"attempt_id"`
	Status  int              `json:"http_status"`
	At      time.Time        `json:"at"`
}

// openModelSends 在首次出网前打开私有目录，拒绝软链接和目录替换。
func openModelSends(state string) (*os.Root, error) {
	if state == "" {
		state = DefaultStateDir()
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, err
	}
	parent, err := os.OpenRoot(state)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err = parent.Mkdir(modelSendsDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		dir, _, err := OpenRuntimeHostPrivateDirectory(parent, modelSendsDir)
		return dir, err
	}
	// Windows 权限继承自状态目录，不能用 Unix 模式位判断。
	before, err := parent.Lstat(modelSendsDir)
	if err != nil || !before.IsDir() {
		return nil, ErrStateCorrupt
	}
	root, err := parent.OpenRoot(modelSendsDir)
	if err != nil {
		return nil, err
	}
	after, err := root.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		root.Close()
		return nil, ErrStateCorrupt
	}
	return root, nil
}

// writeSendRecord 以尝试标识的摘要作为文件名，不将外部标识拼入路径。
func writeSendRecord(root *os.Root, id domain.AttemptID, suffix string, raw []byte) error {
	name := fmt.Sprintf("%x.%s.json", sha256.Sum256([]byte(id)), suffix)
	if runtime.GOOS != "windows" {
		return writeResidentReceipt(root, name, raw)
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	return errors.Join(err, f.Sync(), f.Close())
}

// modelSendLocalFailureV1 只重建旧已知安全哨兵；不保留 guard/IO 的原始错误。
type modelSendLocalFailureV1 struct {
	diagnostic                   *ports.ModelSendDiagnosticV1
	conflict, canceled, deadline bool
}

func newModelSendLocalFailureV1(kind ports.ModelSendFailureKindV1, conflict bool, cause error) error {
	return &modelSendLocalFailureV1{diagnostic: ports.NewModelSendDiagnosticV1(kind), conflict: conflict || errors.Is(cause, ErrTaskConflict), canceled: errors.Is(cause, context.Canceled), deadline: errors.Is(cause, context.DeadlineExceeded)}
}
func (f *modelSendLocalFailureV1) Error() string      { return f.diagnostic.Error() }
func (f *modelSendLocalFailureV1) ErrorClass() string { return f.diagnostic.ErrorClass() }
func (f *modelSendLocalFailureV1) Unwrap() []error {
	copy := *f.diagnostic
	result := []error{&copy}
	if f.conflict {
		result = append(result, ErrTaskConflict)
	}
	if f.canceled {
		result = append(result, context.Canceled)
	}
	if f.deadline {
		result = append(result, context.DeadlineExceeded)
	}
	return result
}

// RoundTrip 每次只向下游提交一次。探测和无 Run 的草案单独生成尝试编号。
func (t modelSendTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil || req.GetBody == nil || req.Method != http.MethodPost || req.Context().Err() != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureRequestV1, true, nil)
	}
	sent := false
	defer func() {
		if !sent {
			_ = req.Body.Close()
		}
	}()
	a, ok := ports.CurrentModelAttempt(req.Context())
	if !ok {
		if t.pinnedRoot != nil {
			return nil, newModelSendLocalFailureV1(ports.ModelSendFailureAttemptV1, true, nil)
		}
		a.ID = domain.NewAttemptID()
	} else if a.ID == "" || a.RemainingOutput < 0 {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureAttemptV1, true, nil)
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureBodyV1, true, nil)
	}
	h := sha256.New()
	n, copyErr := io.Copy(h, body)
	if closeErr := body.Close(); copyErr != nil || closeErr != nil || n == 0 || n != req.ContentLength {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureBodyV1, true, nil)
	}
	root := t.pinnedRoot
	if root == nil {
		root, err = openModelSends(t.stateDir)
		if err != nil {
			return nil, newModelSendLocalFailureV1(ports.ModelSendFailureDirectoryV1, false, nil)
		}
		defer root.Close()
	} else if t.guard == nil || t.guard(req.Context()) != nil {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureGuardBeforeIntentV1, true, nil)
	}
	if t.personalContextDigest != "" && !contract.ValidEvidenceDigest(t.personalContextDigest) {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureContextDigestV1, true, nil)
	}
	intent := modelSendIntent{Attempt: a.ID, Run: a.RunID, Protocol: t.protocol, BodySHA256: fmt.Sprintf("sha256:%x", h.Sum(nil)), Remaining: a.RemainingOutput, At: time.Now().UTC(), PersonalContextDigest: t.personalContextDigest}
	raw, err := json.Marshal(intent)
	if err != nil || writeSendRecord(root, a.ID, "intent", raw) != nil {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureIntentV1, false, nil)
	}
	if err = req.Context().Err(); err != nil {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureContextAfterIntentV1, false, err)
	}
	// 明确选材的个人探索可在实际发送前重新检查用户决定。预留不回补，不重派。
	if t.guard != nil {
		if err := t.guard(req.Context()); err != nil {
			return nil, newModelSendLocalFailureV1(ports.ModelSendFailureGuardAfterIntentV1, false, err)
		}
	}
	if err := req.Context().Err(); err != nil {
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureContextAfterIntentV1, false, err)
	}
	sent = true
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	response, sendErr := next.RoundTrip(req)
	observed := modelHTTPObservation{Attempt: a.ID, At: time.Now().UTC()}
	if response != nil {
		observed.Status = response.StatusCode
	}
	raw, err = json.Marshal(observed)
	if err != nil || writeSendRecord(root, a.ID, "http", raw) != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, newModelSendLocalFailureV1(ports.ModelSendFailureHTTPReceiptV1, false, nil)
	}
	return response, sendErr
}
