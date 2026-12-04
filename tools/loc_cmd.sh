#!/usr/bin/env bash
# =============================================================================
# SPDX-License-Identifier: MPL-2.0
# loc_cmd.sh - ML307C-GC 设备下行命令 / 配置 / 监听 一键脚本
#
# 依赖: mosquitto-clients (mosquitto_pub / mosquitto_sub)
#   macOS:  brew install mosquitto
#   Ubuntu: sudo apt install mosquitto-clients
#
# 用法:
#   ./loc_cmd.sh watch                 # 订阅该设备所有 topic (含定位/状态/回执/配置)
#   ./loc_cmd.sh ack                   # 只订阅命令回执 /cmd/ack
#
#   # 配置(desired/reported, retained)——离线下发也能在上线时补收
#   ./loc_cmd.sh config '<json>'       # 下发期望配置, 自动注入单调 ts, 发到 /config (retained)
#                                      #   字段可选: loc(1-1800) status(5-3600) move(true/false) agnss(0-120)
#                                      #   例: ./loc_cmd.sh config '{"loc":5,"move":true}'
#   ./loc_cmd.sh reported              # 看设备回报的实际生效配置 /config/reported
#   ./loc_cmd.sh config-clear          # 清除 /config 上的 retained desired (空消息)
#
#   # 动作命令(发到 /cmd, 回执在 /cmd/ack)
#   ./loc_cmd.sh cellinfo              # 上报基站(驻留+邻区)信息到 /locinfo
#   ./loc_cmd.sh wifiscan              # WiFi扫描(会短暂断网),结果发到 /locinfo
#   ./loc_cmd.sh gpsdiag               # GPS诊断:各星座可见/有信号卫星数+信噪比
#   ./loc_cmd.sh at '<AT指令>' [tmo]   # 原生AT透传, 响应回 /cmd/ack
#   ./loc_cmd.sh reboot                # 重启设备
#   ./loc_cmd.sh raw '<json>'          # 发任意原始 JSON 到 /cmd (高级)
# =============================================================================

# -------- 连接参数(按你的环境改这几行)--------
# 也可用环境变量覆盖：LOC_MQTT_HOST / LOC_MQTT_PORT / LOC_MQTT_USER / LOC_MQTT_PASS / LOC_MQTT_CAFILE
HOST="${LOC_MQTT_HOST:-mqtt.example.com}"
PORT="${LOC_MQTT_PORT:-8883}"
USER="${LOC_MQTT_USER:-CHANGE-ME}"
PASS="${LOC_MQTT_PASS:-CHANGE-ME}"
CAFILE="${LOC_MQTT_CAFILE:-$HOME/ca.crt}"   # 单向 TLS 的 CA 证书路径
BASE="dev/ml307c_gc"           # 簇前缀,与固件 LOC_TOPIC_BASE 一致
SN="${LOC_SN:-+}"              # 设备SN(=固件取的模组SN)。留空/+ 表示通配所有设备
                               #   单设备操作请设为具体SN: export LOC_SN=<你的SN>
                               #   SN 可在设备日志[ID]/[DIAG]或任意上行消息的"dev"字段看到
# ----------------------------------------------

CMD_TOPIC="${BASE}/${SN}/cmd"
ALL_TOPIC="${BASE}/${SN}/#"

# 公共连接参数(单向 TLS:用 CA 验证服务器)
COMMON=(-h "$HOST" -p "$PORT" -u "$USER" -P "$PASS" --cafile "$CAFILE")

need_sn() {
    case "$SN" in
      ""|"+"|"#") echo "需指定具体设备SN: export LOC_SN=<你的SN> 后重试"; exit 1;;
    esac
}

pub() {
    # $1 = JSON payload ; 发到 /cmd, 发完自动订阅 ack + locinfo 若干秒打印回执。
    need_sn
    local w="${WAIT:-6}"
    local rf="/tmp/loc_resp.$$"
    mosquitto_sub -W "$w" "${COMMON[@]}" \
        -t "${BASE}/${SN}/cmd/ack" -t "${BASE}/${SN}/locinfo" -v > "$rf" 2>/dev/null &
    local sub=$!
    sleep 0.6
    echo ">> pub $CMD_TOPIC : $1   (监听回执 ${w}s, Ctrl-C 可提前退出)"
    mosquitto_pub "${COMMON[@]}" -t "$CMD_TOPIC" -m "$1"
    wait "$sub" 2>/dev/null
    echo "--- 回执 (${w}s 内收到的) ---"
    cat "$rf" 2>/dev/null
    rm -f "$rf"
}

case "$1" in
  watch)
    echo "订阅 $ALL_TOPIC (Ctrl-C 退出)..."
    mosquitto_sub "${COMMON[@]}" -t "$ALL_TOPIC" -v
    ;;
  ack)
    echo "只订阅回执 ${BASE}/${SN}/cmd/ack (Ctrl-C 退出)..."
    mosquitto_sub "${COMMON[@]}" -t "${BASE}/${SN}/cmd/ack" -v
    ;;
  config)
    # 下发期望配置: 自动注入单调 ts(Unix秒), 发到 /config (retained), 再看 /config/reported 回报
    need_sn
    [ -z "$2" ] && { echo "用法: $0 config '{\"loc\":5,\"move\":true}'  (字段: loc/status/move/agnss)"; exit 1; }
    ts=$(date +%s)
    body="$2"
    payload="{\"ts\":${ts},${body#\{}"      # 去掉用户 JSON 开头的 '{' 再拼上 ts
    rf="/tmp/loc_resp.$$"
    mosquitto_sub -W 6 "${COMMON[@]}" -t "${BASE}/${SN}/config/reported" -v > "$rf" 2>/dev/null &
    sub=$!
    sleep 0.6
    echo ">> pub ${BASE}/${SN}/config (retained) : $payload"
    mosquitto_pub "${COMMON[@]}" -t "${BASE}/${SN}/config" -r -m "$payload"
    wait "$sub" 2>/dev/null
    echo "--- config/reported (6s 内收到的) ---"
    cat "$rf" 2>/dev/null; rm -f "$rf"
    ;;
  reported)
    need_sn
    echo "订阅 ${BASE}/${SN}/config/reported (retained, 6s)..."
    mosquitto_sub -W 6 "${COMMON[@]}" -t "${BASE}/${SN}/config/reported" -v
    ;;
  config-clear)
    need_sn
    echo ">> 清除 retained desired: ${BASE}/${SN}/config"
    mosquitto_pub "${COMMON[@]}" -t "${BASE}/${SN}/config" -r -n
    ;;
  cellinfo)
    pub '{"cmd":"cellinfo"}'
    ;;
  wifiscan)
    echo "提示: WiFi扫描会短暂断网, 结果约60-90s后到 /locinfo, 故监听95s..."
    WAIT=95
    pub '{"cmd":"wifiscan"}'
    ;;
  gpsdiag)
    pub '{"cmd":"gpsdiag"}'
    ;;
  at)
    [ -z "$2" ] && { echo "用法: $0 at '<AT指令>' [超时秒]"; exit 1; }
    if [ -n "$3" ]; then
      WAIT=$(( $3 + 6 ))
      pub "{\"cmd\":\"at\",\"at\":\"$2\",\"tmo\":$3}"
    else
      pub "{\"cmd\":\"at\",\"at\":\"$2\"}"
    fi
    ;;
  reboot)
    pub '{"cmd":"reboot"}'
    ;;
  raw)
    [ -z "$2" ] && { echo "用法: $0 raw '<json>'"; exit 1; }
    pub "$2"
    ;;
  *)
    sed -n '2,30p' "$0"   # 打印顶部用法注释
    exit 1
    ;;
esac
