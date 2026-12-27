// [INPUT]: 明确当前工作区及已确认包的真实物理身份。
// [OUTPUT]: 精确原生 .agent/skills/<name> 的固定逐级目录身份事实。
// [POS]: 仅供新原生调用复核；不读取正文、不创建或取得锁、不改变旧CLI启用。
package skills

import (
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/contract"
)

// VerifyReviewedWorkspaceSkillLiteral 核对原工作区与包身份及三个字面目录名。
// 每一级只枚举不超过原候选上限的一级名称/类型，不读取其它包或资源。
// 调用方须继续持有原管理锁完成真正操作；本函数不是持久授权或全局事务。
func VerifyReviewedWorkspaceSkillLiteral(workspace string, workspaceInfo os.FileInfo, name string, packageInfo os.FileInfo) (verified bool) {
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || workspaceInfo == nil || !workspaceInfo.IsDir() ||
		packageInfo == nil || !packageInfo.IsDir() || !ValidSkillName(name) || string(contract.Redact([]byte(name))) != name {
		return false
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return false
	}
	defer func() {
		if root.Close() != nil {
			verified = false
		}
	}()
	workspaceCurrent := func() bool {
		physical, err := filepath.EvalSymlinks(workspace)
		return err == nil && physical == workspace && reviewedSkillRootCurrent(root, workspace, workspaceInfo)
	}
	if !workspaceCurrent() || !reviewedCandidateLiteralDirectory(root, ".agent") {
		return false
	}
	agent, agentInfo, err := openReviewedChild(root, ".agent", workspaceCurrent, false)
	if err != nil {
		return false
	}
	defer func() {
		if agent.Close() != nil {
			verified = false
		}
	}()
	agentCurrent := func() bool {
		return workspaceCurrent() && reviewedChildCurrent(root, ".agent", agent, agentInfo)
	}
	if !agentCurrent() || !reviewedCandidateLiteralDirectory(agent, "skills") {
		return false
	}
	store, storeInfo, err := openReviewedChild(agent, "skills", agentCurrent, false)
	if err != nil {
		return false
	}
	defer func() {
		if store.Close() != nil {
			verified = false
		}
	}()
	storeCurrent := func() bool {
		return agentCurrent() && reviewedChildCurrent(agent, "skills", store, storeInfo)
	}
	if !storeCurrent() || !reviewedCandidateLiteralDirectory(store, name) {
		return false
	}
	pkg, pkgInfo, err := openReviewedChild(store, name, storeCurrent, false)
	if err != nil {
		return false
	}
	defer func() {
		if pkg.Close() != nil {
			verified = false
		}
	}()
	if !os.SameFile(pkgInfo, packageInfo) {
		return false
	}
	current := func() bool {
		return storeCurrent() && reviewedChildCurrent(store, name, pkg, pkgInfo) &&
			reviewedSkillRootCurrent(pkg, filepath.Join(workspace, ".agent", "skills", name), packageInfo)
	}
	return current() && reviewedCandidateLiteralDirectory(root, ".agent") &&
		reviewedCandidateLiteralDirectory(agent, "skills") && reviewedCandidateLiteralDirectory(store, name) && current()
}
