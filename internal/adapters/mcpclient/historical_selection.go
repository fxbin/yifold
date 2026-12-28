package mcpclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"reflect"
	"regexp"
)

// HistoricalSelection 仅核相互绑定的旧目录和单选事实，绝不用于权限或连接。
type HistoricalSelection struct{ Server, Alias, CatalogDigest, ToolDigest string }

var historicalServer = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
var historicalAlias = regexp.MustCompile(`^mcp__[A-Za-z0-9_]{1,59}$`)

func historicalExact(raw json.RawMessage, target any) bool {
	if len(raw) == 0 || len(raw) > 4*config.DefaultMCPMaxCatalogBytes {
		return false
	}
	norm, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil || decode(raw, target) != nil {
		return false
	}
	encoded, err := json.Marshal(target)
	if err != nil {
		return false
	}
	again, err := canonicaljson.NormalizeObjectMembers(encoded)
	return err == nil && bytes.Equal(norm, again)
}

// ReadHistoricalSelection 不查当前配置、凭据、环境或模型声明，也不构造 Manager。
// 原服务器完整配置不在冻结公开配置投影中；这里只验证已记录内容的内部绑定。
func ReadHistoricalSelection(discovery, exposure json.RawMessage) (HistoricalSelection, error) {
	var out HistoricalSelection
	bad := errors.New("historical MCP selection is not confirmed")
	var snapshot Snapshot
	var selected Exposure
	if !historicalExact(discovery, &snapshot) || !historicalExact(exposure, &selected) || snapshot.Version != catalogVersion || selected.Version != catalogVersion || len(selected.Loaded) != 1 || len(snapshot.Tools) < 1 || len(snapshot.Tools) > config.MaxMCPTools || !historicalServer.MatchString(snapshot.Server) || !contract.ValidEvidenceDigest(snapshot.Identity) || !contract.ValidEvidenceDigest(snapshot.Digest) || snapshot.Protocol == "" || len(snapshot.Protocol) > 128 || string(contract.Redact([]byte(snapshot.Server))) != snapshot.Server {
		return out, bad
	}
	digest, e := snapshotDigest(snapshot)
	if e != nil || digest != snapshot.Digest {
		return out, bad
	}
	names := map[string]bool{}
	originals := map[string]bool{}
	matched := false
	chosen := selected.Loaded[0]
	if chosen.Server != snapshot.Server || chosen.CatalogDigest != snapshot.Digest || !historicalAlias.MatchString(chosen.Tool.Name) || string(contract.Redact([]byte(chosen.Tool.Name))) != chosen.Tool.Name {
		return out, bad
	}
	for _, d := range snapshot.Tools {
		digest, e := definitionDigest(d)
		schema, se := decodeSchemaDocument(d.InputSchemaBase64)
		if e != nil || se != nil || len(schema) == 0 || schema[0] != '{' || !validOptionalSchemaDocument(d.OutputSchemaBase64) || !validOptionalSchemaDocument(d.HintsBase64) || !contract.ValidEvidenceDigest(d.SourceDigest) || !contract.ValidEvidenceDigest(d.Digest) || digest != d.Digest || d.OriginalName == "" || d.Name != toolAlias(snapshot.Server, d.OriginalName) || names[d.Name] || originals[d.OriginalName] {
			return out, bad
		}
		names[d.Name] = true
		originals[d.OriginalName] = true
		if d.Name == chosen.Tool.Name {
			if !reflect.DeepEqual(d, chosen.Tool) {
				return out, bad
			}
			matched = true
		}
	}
	if !matched {
		return out, bad
	}
	return HistoricalSelection{snapshot.Server, chosen.Tool.Name, snapshot.Digest, chosen.Tool.Digest}, nil
}
