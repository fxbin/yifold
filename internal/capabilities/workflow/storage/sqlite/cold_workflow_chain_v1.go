package sqlite

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	coldWorkflowMaxEventsV1     = 4096
	coldWorkflowMaxEventBytesV1 = 1 << 20
	coldWorkflowMaxBodyBytesV1  = 64 << 20
)

// ColdWorkflowHeadV1 是原事件链的当前精确链头，不是可重放执行授权。
type ColdWorkflowHeadV1 struct {
	Sequence  uint64 `json:"sequence"`
	EventHash string `json:"event_hash"`
}

// ColdWorkflowChainV1 只包含指定普通 Workflow 的事实及其纯重放；不校验外部制品、Run 或 Task 验收。
type ColdWorkflowChainV1 struct {
	Events   []workflow.Event
	Snapshot *workflow.Snapshot
	Head     ColdWorkflowHeadV1
}

type coldWorkflowFilesV1 struct {
	database, directory, wal, shm os.FileInfo
}

func sameColdWorkflowFileV1(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// 冷读仅接受规范实路径，原数据库、目录及任何空 WAL/既有 SHM 都必须在读取两端保持同一身份。
func observeColdWorkflowFilesV1(path string) (coldWorkflowFilesV1, error) {
	var out coldWorkflowFilesV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return out, workflow.ErrConflict
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	database, err := coldDefinitionFile(path)
	if err != nil {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	directory, err := os.Lstat(filepath.Dir(path))
	if err != nil || !directory.IsDir() {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	readSidecar := func(suffix string) (os.FileInfo, error) {
		info, err := os.Lstat(path + suffix)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.Join(workflow.ErrConflict, err)
		}
		return info, nil
	}
	wal, err := readSidecar("-wal")
	if err != nil || (wal != nil && wal.Size() != 0) {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	shm, err := readSidecar("-shm")
	if err != nil || (shm != nil && wal == nil) {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	// 再核路径及回滚日志：不能让获取边车身份时的目录替换被遗漏。
	now, err := coldDefinitionFile(path)
	if err != nil || !sameColdWorkflowFileV1(database, now) {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	currentDir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !sameColdWorkflowFileV1(directory, currentDir) {
		return out, errors.Join(workflow.ErrConflict, err)
	}
	return coldWorkflowFilesV1{database: database, directory: directory, wal: wal, shm: shm}, nil
}

func (before coldWorkflowFilesV1) same(after coldWorkflowFilesV1) bool {
	return sameColdWorkflowFileV1(before.database, after.database) && sameColdWorkflowFileV1(before.directory, after.directory) && sameColdWorkflowFileV1(before.wal, after.wal) && sameColdWorkflowFileV1(before.shm, after.shm)
}

func validColdWorkflowHeadV1(h ColdWorkflowHeadV1) bool {
	if h.Sequence == 0 || h.Sequence > coldWorkflowMaxEventsV1 || len(h.EventHash) != 64 || strings.ToLower(h.EventHash) != h.EventHash || h.EventHash == workflow.GenesisHash {
		return false
	}
	_, err := hex.DecodeString(h.EventHash)
	return err == nil
}

// ReadColdWorkflowChainV1 冷读原已知工作流的完整当前链。expected 为调用者固定的原数据库实体；
// anchor 为 nil 时只观察当前链头，否则必须与完整现行链头一致（不接受旧前缀）。
// 仅支持普通工作流的现有重放合同；专属保留链须走各自的验证器。不迁移、不检查其他工作流、不修改 SQLite 边车。
func ReadColdWorkflowChainV1(ctx context.Context, path string, expected os.FileInfo, workspaceHash string, id workflow.ID, anchor *ColdWorkflowHeadV1) (out ColdWorkflowChainV1, err error) {
	var zero ColdWorkflowChainV1
	if ctx == nil || expected == nil || !contract.ValidEvidenceDigest(workspaceHash) || !workflow.DefinitionID(id).Valid() {
		return zero, workflow.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	var pin ColdWorkflowHeadV1
	if anchor != nil {
		pin = *anchor
		if !validColdWorkflowHeadV1(pin) {
			return zero, workflow.ErrConflict
		}
	}
	before, err := observeColdWorkflowFilesV1(path)
	if err != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return zero, errors.Join(workflow.ErrConflict, err)
	}
	// immutable 不会获取热 WAL 或创建 SHM；禁止长期打开的通用 Store 移交给上层。
	db, err := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if err != nil {
		return zero, err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		closeErr := db.Close()
		after, observeErr := observeColdWorkflowFilesV1(path)
		if closeErr != nil || observeErr != nil || !before.same(after) || ctx.Err() != nil {
			out = zero
			err = errors.Join(err, workflow.ErrConflict, closeErr, observeErr, ctx.Err())
		}
	}()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	// 只调用既有迁移核验分支：允许已登记的旧 schema1 与现行 schema2，绝不允许新建/升级分支。
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return zero, err
	}
	if version < 1 || version > definitionSchemaVersion {
		return zero, fmt.Errorf("%w: unsupported workflow store schema %d", ErrPersistedContent, version)
	}
	if err := migrateWorkflowEvents(ctx, tx, version); err != nil {
		return zero, err
	}
	if version == definitionSchemaVersion {
		if err := migrateDefinitions(ctx, tx, version); err != nil {
			return zero, err
		}
	}
	// 先只统计选定链，限制遗留异常大事件在重放前的内存占用。
	var count, maxBytes, totalBytes int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(MAX(length(CAST(payload_json AS BLOB))),0),COALESCE(SUM(length(CAST(payload_json AS BLOB))),0) FROM workflow_events WHERE workflow_id=?`, id).Scan(&count, &maxBytes, &totalBytes); err != nil {
		return zero, err
	}
	if count == 0 {
		return zero, sql.ErrNoRows
	}
	if count < 1 || count > coldWorkflowMaxEventsV1 || maxBytes < 1 || maxBytes > coldWorkflowMaxEventBytesV1 || totalBytes < 1 || totalBytes > coldWorkflowMaxBodyBytesV1 || anchor != nil && uint64(count) != pin.Sequence {
		return zero, workflow.ErrConflict
	}
	rows, err := tx.QueryContext(ctx, loadWorkflowEventsSQL, id)
	if err != nil {
		return zero, err
	}
	events := make([]workflow.Event, 0, int(count))
	for rows.Next() {
		event, scanErr := scanWorkflowEvent(rows)
		if scanErr != nil {
			_ = rows.Close()
			return zero, scanErr
		}
		if event.WorkflowID != id || len(events) >= int(count) {
			_ = rows.Close()
			return zero, ErrPersistedContent
		}
		if event.WorkspaceHash != workspaceHash {
			_ = rows.Close()
			// 首行与明确工作区不符是定位冲突；同链后续行换工作区才是持久事实损坏。
			if len(events) == 0 {
				return zero, workflow.ErrConflict
			}
			return zero, ErrPersistedContent
		}
		events = append(events, event)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return zero, err
	}
	if len(events) != int(count) {
		return zero, ErrPersistedContent
	}
	snapshot, err := workflow.Project(events)
	if err != nil {
		return zero, fmt.Errorf("%w: replay selected ordinary workflow: %v", ErrPersistedContent, err)
	}
	head := ColdWorkflowHeadV1{Sequence: events[len(events)-1].Seq, EventHash: events[len(events)-1].EventHash}
	if !validColdWorkflowHeadV1(head) || snapshot.WorkflowID != id || snapshot.WorkspaceHash != workspaceHash || snapshot.LastSeq != head.Sequence {
		return zero, ErrPersistedContent
	}
	if anchor != nil && pin != head {
		return zero, workflow.ErrConflict
	}
	if err := tx.Rollback(); err != nil {
		return zero, err
	}
	return ColdWorkflowChainV1{Events: events, Snapshot: snapshot, Head: head}, nil
}
