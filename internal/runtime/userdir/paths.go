// [INPUT]: 当前用户主目录和安全相对名。
// [OUTPUT]: 返回独立的 YiFold 用户资源路径。
// [POS]: 只解析路径，不创建目录或迁移旧数据。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// Package userdir 统一当前用户的 YiFold 根目录。
// Author: fxbin
package userdir

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrUnavailable 表示无法确定当前用户主目录，调用方可按自身合同跳过可选用户来源。
var ErrUnavailable = errors.New("current user home directory is unavailable")

// Root 返回跨平台一致的 ~/.yifold；只计算路径，不创建或迁移用户数据。
func Root() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", ErrUnavailable
	}
	return filepath.Join(home, ".yifold"), nil
}

// Path 返回当前用户资源的统一读写位置，只接收代码内定义的安全相对名称。
func Path(relative string) (string, error) {
	if !filepath.IsLocal(relative) || relative == "." || filepath.Clean(relative) != relative {
		return "", errors.New("invalid user resource name")
	}
	root, err := Root()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, relative), nil
}
