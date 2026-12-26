#!/usr/bin/env python3
# [INPUT]: Git 忽略规则与完整索引检查脚本。
# [OUTPUT]: 验证决策笔记准入和强制暂存时的隐私拒绝。
# [POS]: 只操作独立临时仓库，不触碰当前仓库的索引。
# [PROTOCOL]: Update this header on change, then check AGENTS.md
"""验证本地忽略和公开内容检查的实际边界。"""

import os
import shutil
import subprocess
import tempfile
from pathlib import Path

source = Path(__file__).resolve().parents[2]
guard = source / ".github/scripts/check-public-tree.sh"


def check(*args, want=0):
    result = subprocess.run(args, cwd=repo, capture_output=True, env=isolated)
    if result.returncode != want:
        raise RuntimeError(f"{args!r} returned {result.returncode}, expected {want}")
    return result


with tempfile.TemporaryDirectory() as tmp:
    repo = Path(tmp)
    isolated = {"HOME": tmp, "PATH": os.environ["PATH"], "GIT_CONFIG_NOSYSTEM": "1"}
    check("git", "init", "-q")
    shutil.copyfile(source / ".gitignore", repo / ".gitignore")
    for name in (".agents/notes/README.md", ".agents/notes/2024-02-29-input.md"):
        path = repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("public", encoding="utf-8")
        check("git", "add", "--", name)
    check("bash", guard)
    for name in (
        ".agents/state/current.md",
        ".agents/evidence/check.json",
        "nested/.AGENTS/Evidence/output.log",
        "sub/.agents/state/record.md",
        ".agents/notes/abcd-ef-gh-private.md",
        ".agents/notes/2026-12-26-dir.md/raw.txt",
        ".agents/notes/2025-02-29-bad.md",
        ".agents/notes/2026-12-26-link.md",
        r"nested\.agents\state\check.txt",
    ):
        path = repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        if name.endswith("-link.md"):
            path.symlink_to("README.md")
        else:
            path.write_text("private", encoding="utf-8")
        if name.endswith(("current.md", ".json", ".log", "record.md", "private.md", "raw.txt")):
            check("git", "check-ignore", "-q", "--", name)
        check("git", "add", "-f", "--", name)
        denied = check("bash", guard, want=1)
        if denied.stdout or denied.stderr.decode().strip() != "版本库含非公开的 DevProof 材料。":
            raise RuntimeError("unexpected public-tree diagnostic")
        check("git", "rm", "-q", "--cached", "--", name)
    check("bash", guard)
    print("DevProof public-tree boundaries OK")
