#!/usr/bin/env bash
#
# 多端并行开发入口：同时起 plugins:dev / server:dev / web:dev。
#
# 为什么单独有这条命令：根目录的 `task dev` 是**顺序**派发，第一个长驻端会占住
# 终端，后面的端根本没机会跑——那是模板刻意保留的语义（根 Taskfile 里有注释），
# 不改它、也不拿它当并行入口。想同时开发三端时用这条命令。
#
# 收到 SIGINT / SIGTERM 时统一回收：每个端都是独立的进程组，逐组 kill 才能连带
# 收掉它们自己起的子进程（air 起的服务、vite 的 esbuild…）。只 kill 父进程的话，
# 子进程会留下继续占端口，下一次启动就是 "address already in use"。

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

info() { printf '· %s\n' "$1"; }
die() { printf '✗ %s\n' "$1" >&2; exit 1; }

# 插件产物的位置由框架决定：服务端按目录加载插件，所以把路径告诉它。
# 服务端只认 PLUGIN_DIR 这一个配置项，不认识别的端的项目——两侧因此不必互相引用。
PLUGIN_DIR="${PLUGIN_DIR:-$ROOT/apps/plugins/dist}"
export PLUGIN_DIR

# 启 job control：这样每个后台任务都是独立的进程组，能整组回收。
set -m

PIDS=()
NAMES=()

start() {
  local name="$1"
  shift
  info "启动 $name"
  "$@" &
  PIDS+=("$!")
  NAMES+=("$name")
}

cleanup() {
  trap - INT TERM EXIT
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] || continue
    kill -TERM "-$pid" 2>/dev/null || true
  done
  # 先给一点时间优雅退出，再强制回收：服务端的优雅关闭要刷缓存快照、收连接池。
  sleep 1
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] || continue
    kill -KILL "-$pid" 2>/dev/null || true
  done
}
trap cleanup INT TERM EXIT

start plugins task plugins:dev
start server task server:dev
start web task web:dev

status=0
for i in "${!PIDS[@]}"; do
  if ! wait "${PIDS[$i]}"; then
    printf '✗ %s 已退出（其余端仍在运行，Ctrl-C 结束）\n' "${NAMES[$i]}" >&2
    status=1
  fi
done
exit "$status"
