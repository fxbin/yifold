#!/usr/bin/env bash
# [INPUT]: 完整索引、DevProof 决策文件规则与个人路径模式。
# [OUTPUT]: 本地材料、私有配置、日志或个人桌面路径入库时返回失败。
# [POS]: 提交前和 CI 共用。仅报告类别，不打印路径或正文。
# [PROTOCOL]: Update this header on change, then check AGENTS.md

set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
# 检查完整索引，覆盖强制暂存和已跟踪文件。
# 仅允许顶层、普通文件形式的决策笔记和索引。
git ls-files --stage -z | python3 -c '
import datetime, re, sys
for record in sys.stdin.buffer.read().split(b"\0"):
    if not record:
        continue
    meta, name = record.split(b"\t", 1)
    path = name.replace(b"\\", b"/").lower().split(b"/")
    if b".agents" not in path:
        continue
    allowed = name == b".agents/notes/README.md"
    note = re.fullmatch(rb"\.agents/notes/([0-9]{4}-[0-9]{2}-[0-9]{2})-[^/\\\r\n]+\.md", name)
    if note:
        try:
            datetime.date.fromisoformat(note[1].decode("ascii"))
            allowed = True
        except ValueError:
            pass
    if not allowed or meta.split()[0] != b"100644" or meta.split()[2] != b"0":
        sys.exit("版本库含非公开的 DevProof 材料。")
'
tracked=$(git ls-files -- docs .agent .yifold benchmarks results .env '.env.*' ':(glob)**/keys.env')
if [[ -n "$tracked" ]]; then
  echo '版本库含本地材料或私有配置。' >&2
  exit 1
fi
if git grep --cached -qI -E '/(Users|home)/[^/[:space:]]+/(Desktop|Documents|Downloads)/|[A-Za-z]:[\\/]+Users[\\/]+[^\\/]+[\\/]+(Desktop|Documents|Downloads)[\\/]' --; then
  echo '检测到个人目录路径。请改用虚构工作区。' >&2
  exit 1
else
  result=$?
  [[ "$result" == 1 ]] || exit "$result"
fi
