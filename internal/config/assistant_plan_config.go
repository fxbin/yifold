package config

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

const assistantPlanConfigLimit = 1 << 20

// LoadAssistantBaseForReview 只读取现有用户级连接配置，不跟随配置文件/目录链接。
// 原常规 CLI 装载行为不变；只读计划用同一固定字节执行既有解析与环境元数据合并。
func LoadAssistantBaseForReview() (Config, error) {
	path, err := UserConfigPath()
	if err != nil {
		return Config{}, err
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return Config{}, err
	}
	if !dirInfo.IsDir() {
		return Config{}, errors.New("assistant config directory unavailable")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Config{}, errors.New("assistant config directory unavailable")
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(dirInfo, actual) {
		return Config{}, errors.New("assistant config directory changed")
	}
	info, err := root.Lstat(name)
	if err != nil {
		return Config{}, err
	}
	data, err := readAssistantPlanConfigPinned(root, name, info)
	if err != nil {
		return Config{}, err
	}
	last, err := os.Lstat(dir)
	if err != nil || !last.IsDir() || !os.SameFile(dirInfo, last) {
		return Config{}, errors.New("assistant config directory changed")
	}
	return loadConfigurationWithReader(path, Overrides{}, true, func(string) ([]byte, error) { return data, nil })
}

func validAssistantPlanConfigInfo(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Size() >= 0 && info.Size() <= assistantPlanConfigLimit
}

// 先核路径观察，再非阻塞打开并核实际文件句柄；不读取替换对象。
func readAssistantPlanConfigPinned(root *os.Root, name string, expected os.FileInfo) ([]byte, error) {
	if !validAssistantPlanConfigInfo(expected) {
		return nil, errors.New("assistant config must be a bounded regular file")
	}
	file, err := openAssistantPlanConfig(root, name)
	if err != nil {
		return nil, errors.New("assistant config changed or unavailable")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !validAssistantPlanConfigInfo(opened) || !os.SameFile(expected, opened) || opened.Size() != expected.Size() || !opened.ModTime().Equal(expected.ModTime()) {
		return nil, errors.New("assistant config file changed")
	}
	data, err := io.ReadAll(io.LimitReader(file, assistantPlanConfigLimit+1))
	if err != nil || int64(len(data)) != opened.Size() || len(data) > assistantPlanConfigLimit {
		return nil, errors.New("assistant config read incomplete")
	}
	after, err := file.Stat()
	if err != nil || !validAssistantPlanConfigInfo(after) || !os.SameFile(opened, after) || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return nil, errors.New("assistant config file changed")
	}
	current, err := root.Lstat(name)
	if err != nil || !validAssistantPlanConfigInfo(current) || !os.SameFile(opened, current) || current.Size() != opened.Size() || !current.ModTime().Equal(opened.ModTime()) {
		return nil, errors.New("assistant config path changed")
	}
	return data, nil
}
