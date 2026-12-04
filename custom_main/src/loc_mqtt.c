/**
 * @file    loc_mqtt.c
 * @brief   ML307C-GC 内置GNSS定位 + MQTT周期上报
 * @copyright Copyright (c) 2026 locator authors. SPDX-License-Identifier: MPL-2.0
 *
 * 流程：
 *   1. 等待模组 PDP 激活（网络就绪）
 *   2. 打开内置 GNSS（GPS/BDS/QZSS/GLONASS，开启 AGNSS 加速首次定位）
 *   3. 连接自建 MQTT 服务器（异步，连接结果由 connack 回调判断）
 *   4. 周期读取定位信息，打包 JSON，发布到上报 topic
 *   5. 断线自动重连（SDK 内置重连 + 应用层兜底重连）
 */

/****************************************************************************
 * Included Files
 ****************************************************************************/
#include <string.h>
#include <stdio.h>
#include <stdlib.h>
#include <stdbool.h>
#include <math.h>

#include "cm_os.h"
#include "cm_sys.h"
#include "cm_rtc.h"
#include "cm_gnss.h"
#include "cm_mqtt.h"
#include "cm_ssl.h"
#include "cm_modem.h"
#include "cm_pm.h"
#include "cm_fota.h"
#include "cm_fs.h"

#include "app_version.h"
#include "loc_net.h"
#include "loc_dbg.h"
#include "loc_mqtt.h"
#include "loc_id.h"
#include "loc_cred.h"
#include "loc_cfg.h"
#include "loc_agnss.h"
#include "loc_at.h"
#include "loc_locaux.h"
#include "loc_diag.h"
#include "loc_ota.h"
#include "loc_pm.h"

/****************************************************************************
 * 配置项
 *
 * 服务器地址、账号、一机一密开关在本地文件 loc_secrets.h 中定义（经 loc_cred.h 引入，
 * 不入库）。模板见 custom_main/inc/loc_secrets.example.h。
 ****************************************************************************/
#ifndef LOC_MQTT_HOST
#error "loc_secrets.h 必须定义 LOC_MQTT_HOST（参考 loc_secrets.example.h）"
#endif
#ifndef LOC_MQTT_PORT
#define LOC_MQTT_PORT          8883                   /* MQTTS端口                 */
#endif
/* 客户端ID = 设备SN(loc_id_dev())，需全局唯一 */
#ifndef LOC_MQTT_USERNAME
#define LOC_MQTT_USERNAME      NULL                   /* 用户名，无则为 NULL        */
#endif
#ifndef LOC_MQTT_PASSWORD
#define LOC_MQTT_PASSWORD      NULL                   /* 密码，无则为 NULL          */
#endif
/* 一机一密开关。默认 0：使用共享账号 LOC_MQTT_USERNAME/PASSWORD。
   仅当服务端 broker 已切到 mosquitto-go-auth HTTP 后端(指向 /api/mqtt/... 路径)后，再改为 1：
   username="SN|IMEI"、password=HMAC(LOC_DEVICE_SECRET,"v1|SN|IMEI")[:32](见 loc_cred.h)。
   ⚠ 若 broker 仍是共享鉴权却把此处设为 1，设备会鉴权失败掉线。 */
#ifndef LOC_USE_DERIVED_CRED
#define LOC_USE_DERIVED_CRED   0
#endif
/* 位置上报topic = loc_id_topic_location() */
#define LOC_MQTT_KEEPALIVE     120                    /* 保活心跳，单位 s          */

#define LOC_MQTT_USE_SSL       1                      /* 1:MQTTS  0:MQTT          */
#define LOC_SSL_ID             1                      /* SSL通道号，范围 0-5       */
/* TLS校验方式: 0-不校验(仅加密,易被中间人) 1-单向(用CA验证服务器,推荐) 2-双向 */
#define LOC_TLS_VERIFY         1

#define LOC_REPORT_ONLY_FIXED  1                      /* 1:仅在定位有效(fix>=2)时上报，跳过无定位漂移点 */
#define LOC_PUBLISH_QOS        CM_MQTT_QOS_1          /* 上报QoS等级               */

/* 1: 允许通过 MQTT 下发原生 AT 指令透传(调试/运维用)。生产环境可设 0 关闭以收紧攻击面。
   注意：这是裸 AT 直通，能改 APN/重启/读卡信息等，务必确保 MQTT 鉴权与 TLS 已开。 */
#define LOC_CMD_AT_ENABLE      1

/*
 * 上报节奏（间隔/位移触发开关由 loc_cfg 提供，可远程修改）：
 *   每 LOC_TICK_S 采样一次并判断是否上报：
 *   - 位移触发开(move_trigger=1)：
 *       移动(位移>=LOC_MOVE_DIST_M 且 距上次>=上报间隔) -> 上报；
 *       静止 -> 距上次>=心跳间隔(=max(上报间隔, LOC_IDLE_INTERVAL_S)) 才发一次。
 *   - 位移触发关(move_trigger=0)：固定每 上报间隔 上报一次。
 * “上报间隔”取 loc_cfg_get_loc_interval()（1~1800s）。
 */
#define LOC_TICK_S             1                      /* 采样/判断周期，单位 s      */
#define LOC_MOVE_DIST_M        15.0f                  /* 位移超过此距离视为移动(米) */
#define LOC_IDLE_INTERVAL_S    300                    /* 静止心跳间隔下限(s)        */

/*
 * 冷启动 LBS 种子：尚未定位(fix<2)期间，周期性把基站原始数据上报到 locinfo(空 req)，
 * 触发服务器自动 LBS 解析(高德)并回传 {"cmd":"seed",...}，注入 AGNSS 参考点加速首次定位。
 * 一旦定位到位(fix>=2)立即停止；最多尝试 LOC_SEED_BOOT_TRIES 次，每次约 LOC_SEED_BOOT_S 秒
 * (与服务器 lbsMinInterval=30s 节流对齐，避免多余的高德配额消耗)。
 */
#define LOC_SEED_BOOT_TRIES    5                       /* 冷启动最多请求种子次数    */
#define LOC_SEED_BOOT_S        30                      /* 两次种子请求最小间隔(s)   */
#define LOC_SEED_FIRST_WAIT_S  5                       /* 首连后延迟首次请求(s)     */

/*
 * 服务器 CA 证书（PEM）定义于本地文件 loc_ca_cert.h（不入库），用 tools/gen_ca_header.py 生成：
 *   python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h
 * 重新签发证书后重跑该脚本即可，无需手改。模板见 loc_ca_cert.example.h。
 * (LOC_TLS_VERIFY=0 时不会用到此证书。)
 */
#if defined(__has_include)
#  if !__has_include("loc_ca_cert.h")
#    error "缺少 custom_main/inc/loc_ca_cert.h：用 tools/gen_ca_header.py 生成，或复制 loc_ca_cert.example.h（该文件不入库）"
#  endif
#endif
#include "loc_ca_cert.h"

/****************************************************************************
 * Private Data
 ****************************************************************************/
static osThreadId_t       s_loc_task        = NULL;
static cm_mqtt_client_t  *s_mqtt_client      = NULL;
/* MQTT连接状态，由 connack 回调异步更新 */
static volatile cm_mqtt_conn_state_e s_conn_state = CM_MQTT_CONN_STATE_CLIENT_SHUTDOWN;

/* 订阅确认：0=待定 1=成功 -1=被拒(128)，由 __suback_cb 更新 */
static volatile int s_suback_ok   = 0;
/* 最近一条 QoS1 发布是否已收到 puback（无法按 msgid 精确配对，尽力而为） */
static volatile int s_puback_seen = 0;
/* FOTA 结果错误码(非0=失败)，由 SDK 回调置位、主循环上报后清零 */
static volatile int s_fota_err    = 0;

/* 前置声明（互相引用） */
static void loc_on_connected(void);

/****************************************************************************
 * MQTT 回调
 ****************************************************************************/
static int __connack_cb(cm_mqtt_client_t *client, int session, cm_mqtt_conn_state_e conn_res)
{
    (void)client;
    (void)session;
    s_conn_state = conn_res;
    loc_dbg_printf("[LOC] mqtt connack: %d", conn_res);
    return 0;
}

static int __puback_cb(cm_mqtt_client_t *client, unsigned short msgid, char dup)
{
    (void)client;
    (void)dup;
    s_puback_seen = 1;
    loc_dbg_printf("[LOC] mqtt puback: msgid=%d", msgid);
    return 0;
}

static int __timeout_cb(cm_mqtt_client_t *client, unsigned short msgid)
{
    (void)client;
    loc_dbg_printf("[LOC] mqtt send timeout: msgid=%d", msgid);
    return 0;
}

/* 订阅确认回调：qos[i]==128 表示该 topic 订阅被拒（如 broker ACL 拒绝） */
static int __suback_cb(cm_mqtt_client_t *client, unsigned short msgid, int count, int qos[])
{
    (void)client; (void)msgid;
    int ok = 1;
    for (int i = 0; i < count; i++)
        if (qos[i] == 128) ok = 0;
    s_suback_ok = ok ? 1 : -1;
    loc_dbg_printf("[LOC] mqtt suback: count=%d ok=%d", count, ok);
    return 0;
}

/* FOTA 结果回调（SDK 上下文，仅置错误码、禁止阻塞；大系统执行 FOTA 出错时才回调） */
static void fota_result_cb(cm_fota_error_e error)
{
    s_fota_err = (int)error;
}

/* 等待最近一条 QoS1 发布的 puback，最多 max_ms（尽力而为，用于重启/升级前确保回执发出） */
static void wait_puback(int max_ms)
{
    for (int i = 0; i * 50 < max_ms && !s_puback_seen; i++) osDelay(50 / 5);
}

/****************************************************************************
 * 下行命令通道：订阅 LOC_TOPIC_CMD，回调里只拷贝投递，处理放主循环（不阻塞协议栈）
 ****************************************************************************/
#define LOC_CMD_MAX    256
#define LOC_CFG_MAX    256
#define LOC_CMD_QUEUE  4                         /* 命令 FIFO 深度：同 tick 连发不再丢命令 */
static char            s_cmd_ring[LOC_CMD_QUEUE][LOC_CMD_MAX]; /* 命令环形队列(各槽已补 '\0') */
static volatile int    s_cmd_head    = 0;        /* 队首下标 */
static volatile int    s_cmd_count   = 0;        /* 队列内待处理命令数 */
static char            s_cfg_buf[LOC_CFG_MAX];   /* 待处理 desired 配置(已补 '\0') */
static volatile int    s_cfg_pending = 0;
static osMutexId_t     s_cmd_mtx     = NULL;     /* 同时保护命令队列与配置缓冲 */

/* 【GSA统一】最近一次 GNSS 定位模式【归一化:0=无定位 2=2D 3=3D】，供 status(gfix)/pm/
   种子循环消费。由 loc_report_once() 经 loc_diag_fix_mode(NMEA GSA 权威快照优先)写入。 */
static volatile int    s_gnss_fix    = 0;
int loc_gnss_fix(void) { return s_gnss_fix; }

/* s->c publish 回调：收到下行消息（payload 非 '\0' 结尾，按 payload_len 处理） */
static int __publish_cb(cm_mqtt_client_t *client, unsigned short msgid,
                        char *topic, int total_len, int payload_len, char *payload)
{
    (void)client; (void)msgid;

    if (topic == NULL) return 0;

    int n = payload_len;
    if (n < 0) n = 0;

    /* SDK 对 topic+msg 超 512 字节的下行会分包投递(payload_len<total_len)。cmd/config
       下行均 <256B，分包/超长必是异常，若按分片处理会把截断的 JSON 误解析出错误值，
       故整包超本地缓冲或分片一律丢弃。 */
    if (payload_len < total_len || total_len > LOC_CMD_MAX - 1)
    {
        loc_dbg_printf("[MQTT] drop oversize/frag downlink total=%d cur=%d", total_len, payload_len);
        return 0;
    }

    if (strcmp(topic, loc_id_topic_cmd()) == 0)
    {
        if (n > LOC_CMD_MAX - 1) n = LOC_CMD_MAX - 1;
        if (s_cmd_mtx) osMutexAcquire(s_cmd_mtx, osWaitForever);
        if (s_cmd_count == LOC_CMD_QUEUE) {   /* 队列满(极少)：丢最旧一条，保留新命令 */
            s_cmd_head = (s_cmd_head + 1) % LOC_CMD_QUEUE;
            s_cmd_count--;
        }
        int tail = (s_cmd_head + s_cmd_count) % LOC_CMD_QUEUE;
        memcpy(s_cmd_ring[tail], payload, n);
        s_cmd_ring[tail][n] = '\0';
        s_cmd_count++;
        if (s_cmd_mtx) osMutexRelease(s_cmd_mtx);
        loc_dbg_printf("[CMD] recv %d bytes (queued=%d)", n, s_cmd_count);

        /* 休眠神圣：仅 "wake" 命令才唤醒设备打断休眠；其它命令(gpsdiag/定位/OTA…)
           不打断睡眠，留待下一个汇报窗口(设备醒来时)排空处理。避免卫星详情等高频轮询
           把设备反复吵醒导致睡不着。非休眠态(P0)照常由主循环处理，无需唤醒。 */
        if (loc_pm_get_mode() != LOC_PM_P0 && strstr(s_cmd_ring[tail], "\"wake\"") != NULL)
            loc_pm_wake("mqtt-wake");
    }
    else if (strcmp(topic, loc_id_topic_config()) == 0)
    {
        if (n > LOC_CFG_MAX - 1) n = LOC_CFG_MAX - 1;
        if (s_cmd_mtx) osMutexAcquire(s_cmd_mtx, osWaitForever);
        memcpy(s_cfg_buf, payload, n);
        s_cfg_buf[n] = '\0';           /* 空 payload(清除 retained)→ buf[0]='\0'，处理时因无 ts 丢弃 */
        s_cfg_pending = 1;             /* 覆盖式：新 desired 顶掉未处理的旧 desired */
        if (s_cmd_mtx) osMutexRelease(s_cmd_mtx);
        loc_dbg_printf("[CFG] desired recv %d bytes", n);
        /* 配置(desired)属设置类，不打断睡眠：下一个汇报窗口设备醒来时会拉取 retained 并应用。 */
    }
    return 0;
}

/* 极简 JSON 取值：仅适配我们自己的命令格式（受控输入），buf 须为 '\0' 结尾 */
static int json_get_int(const char *s, const char *key, long *out)
{
    char pat[40];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(s, pat);
    if (!p) return 0;
    p = strchr(p + strlen(pat), ':');
    if (!p) return 0;
    p++;
    while (*p == ' ' || *p == '\t') p++;
    char *end = NULL;
    long v = strtol(p, &end, 10);
    if (end == p) return 0;
    *out = v;
    return 1;
}

/* 解析浮点字段(如经纬度)。命中返回 1 并写 *out；未找到或无法解析返回 0。 */
static int json_get_float(const char *s, const char *key, float *out)
{
    char pat[40];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(s, pat);
    if (!p) return 0;
    p = strchr(p + strlen(pat), ':');
    if (!p) return 0;
    p++;
    while (*p == ' ' || *p == '\t') p++;
    char *end = NULL;
    float v = strtof(p, &end);
    if (end == p) return 0;
    *out = v;
    return 1;
}

/* 解析布尔字段：接受 JSON 的 true/false，也兼容数字 1/0(向后兼容旧客户端)。
   命中返回 1 并写 *out(0/1)；未找到或无法解析返回 0。 */
static int json_get_bool(const char *s, const char *key, int *out)
{
    char pat[40];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(s, pat);
    if (!p) return 0;
    p = strchr(p + strlen(pat), ':');
    if (!p) return 0;
    p++;
    while (*p == ' ' || *p == '\t') p++;
    if (strncmp(p, "true", 4) == 0)  { *out = 1; return 1; }
    if (strncmp(p, "false", 5) == 0) { *out = 0; return 1; }
    char *end = NULL;
    long v = strtol(p, &end, 10);   /* 兼容旧式 "on":1 / "on":0 */
    if (end == p) return 0;
    *out = (v != 0);
    return 1;
}

/* 单个十六进制字符转数值，非法返回 -1 */
static int json_hexval(char c)
{
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

static int json_get_str(const char *s, const char *key, char *out, int outsz)
{
    char pat[40];
    snprintf(pat, sizeof(pat), "\"%s\"", key);
    const char *p = strstr(s, pat);
    if (!p) return 0;
    p = strchr(p + strlen(pat), ':');
    if (!p) return 0;
    p++;
    while (*p == ' ' || *p == '\t') p++;
    if (*p != '"') return 0;
    p++;
    /* 正确解析 JSON 字符串值：字符串在【未转义】的 '"' 处结束；反斜杠转义需还原，
       否则含引号的值(如 at 透传 AT+CGDCONT=...,"apn" / AT+MLPMCFG="x")会在内层引号处被截断。 */
    int i = 0;
    while (*p && *p != '"' && i < outsz - 1)
    {
        if (*p == '\\' && p[1] != '\0')
        {
            p++;                                   /* 跳过反斜杠，看转义符 */
            switch (*p)
            {
            case 'n': out[i++] = '\n'; break;
            case 'r': out[i++] = '\r'; break;
            case 't': out[i++] = '\t'; break;
            case 'b': out[i++] = '\b'; break;
            case 'f': out[i++] = '\f'; break;
            case 'u':                              /* \uXXXX：取低字节兜底(AT 场景基本不会出现) */
            {
                int h1 = p[1] ? json_hexval(p[1]) : -1;
                int h2 = (p[1] && p[2]) ? json_hexval(p[2]) : -1;
                int h3 = (p[1] && p[2] && p[3]) ? json_hexval(p[3]) : -1;
                int h4 = (p[1] && p[2] && p[3] && p[4]) ? json_hexval(p[4]) : -1;
                if (h1 >= 0 && h2 >= 0 && h3 >= 0 && h4 >= 0)
                {
                    out[i++] = (char)((h3 << 4) | h4);  /* 低字节 */
                    p += 4;
                }
                break;
            }
            default:  out[i++] = *p; break;        /* \" \\ \/ 及其它 → 原字符 */
            }
            if (*p) p++;
        }
        else
        {
            out[i++] = *p++;
        }
    }
    out[i] = '\0';
    return (*p == '"') ? 1 : 0;
}

/* 把原始文本转义为 JSON 字符串内容(不含外层引号)，写入 dst。返回写入字节数。
   " \ 转义；\r \n \t 转成可见转义；其余控制字符(<0x20)丢弃。 */
static int json_escape(char *dst, int dstsz, const char *src)
{
    int o = 0;
    for (const unsigned char *p = (const unsigned char *)src; *p && o < dstsz - 3; p++)
    {
        unsigned char c = *p;
        if      (c == '"' || c == '\\') { dst[o++] = '\\'; dst[o++] = (char)c; }
        else if (c == '\r')             { dst[o++] = '\\'; dst[o++] = 'r'; }
        else if (c == '\n')             { dst[o++] = '\\'; dst[o++] = 'n'; }
        else if (c == '\t')             { dst[o++] = '\\'; dst[o++] = 't'; }
        else if (c >= 0x20)             { dst[o++] = (char)c; }
        /* 其余控制字符丢弃 */
    }
    dst[o] = '\0';
    return o;
}

/* 发布命令回执到 LOC_TOPIC_ACK，extra 形如 ,"sec":30（可为 NULL） */
static void cmd_ack(const char *cmd, int ok, const char *extra)
{
    char p[160];
    int n = snprintf(p, sizeof(p), "{\"cmd\":\"%s\",\"ok\":%s%s}",
                     cmd ? cmd : "?", ok ? "true" : "false", extra ? extra : "");
    if (n <= 0) return;
    if (n >= (int)sizeof(p)) n = (int)sizeof(p) - 1;   /* 截断夹紧，防越界读 */
    loc_mqtt_publish(loc_id_topic_ack(), p, n, 0);
}

/* 处理一条待执行命令（在主循环上下文调用） */
static void loc_cmd_process(void)
{
    char buf[LOC_CMD_MAX];

    /* Dequeue one command per call; queued commands drain on subsequent ticks. */
    if (s_cmd_count == 0) return;
    if (s_cmd_mtx) osMutexAcquire(s_cmd_mtx, osWaitForever);
    if (s_cmd_count == 0) { if (s_cmd_mtx) osMutexRelease(s_cmd_mtx); return; }
    memcpy(buf, s_cmd_ring[s_cmd_head], sizeof(buf));
    s_cmd_head = (s_cmd_head + 1) % LOC_CMD_QUEUE;
    s_cmd_count--;
    if (s_cmd_mtx) osMutexRelease(s_cmd_mtx);

    char cmd[32] = {0};
    if (!json_get_str(buf, "cmd", cmd, sizeof(cmd)))
    {
        loc_dbg_printf("[CMD] no 'cmd' field");
        cmd_ack("?", 0, NULL);
        return;
    }
    loc_dbg_printf("[CMD] process: %s", cmd);

    /* 服务器下发定位命令时带的请求随机码，原样回带到 locinfo 供请求/响应配对 */
    char req[33] = {0};
    json_get_str(buf, "req", req, sizeof(req));

    /* 配置类下发已迁移到 config(desired)/config/reported 通道，见 loc_cfg_process()。
       cmd topic 仅保留动作类命令。 */
    if (strcmp(cmd, "cellinfo") == 0)
    {
        int n = loc_locaux_report_cells(req);   /* 同步：取驻留+邻区发 locinfo */
        char extra[24];
        snprintf(extra, sizeof(extra), ",\"n\":%d", n);
        cmd_ack(cmd, n > 0, extra);
    }
    else if (strcmp(cmd, "wifiscan") == 0)
    {
        int ok = (loc_locaux_request_wifi(req) == 0);  /* 异步：worker 关射频扫描，完成后发 locinfo */
        cmd_ack(cmd, ok, ok ? ",\"started\":true" : ",\"busy\":true");
    }
    else if (strcmp(cmd, "gpsdiag") == 0)
    {
        /* GPS 诊断：各星座可见/有信号卫星数 + 信噪比，发到 ack(数据较大，单独构包) */
        char out[400];
        int  off = loc_diag_build_diag(out, sizeof(out));
        if (off > 0 && off < (int)sizeof(out))
            loc_mqtt_publish(loc_id_topic_ack(), out, off, 0);
    }
#if LOC_CMD_AT_ENABLE
    else if (strcmp(cmd, "at") == 0)
    {
        /* 原生 AT 透传：{"cmd":"at","at":"AT+CSQ","tmo":5}
           响应另发一条到 ack topic(可能多行/含特殊字符，故单独构包+转义，不走 cmd_ack 的小buf) */
        char at[200] = {0};
        if (!json_get_str(buf, "at", at, sizeof(at)))
        {
            cmd_ack(cmd, 0, NULL);
        }
        else
        {
            long tmo = 5;                       /* SDK 同步接口不建议 >5s，默认5 */
            json_get_int(buf, "tmo", &tmo);

            char rsp[512] = {0};
            int  rl = loc_at_exec(at, rsp, sizeof(rsp), (int)tmo);

            char esc[600];
            json_escape(esc, sizeof(esc), (rl >= 0) ? rsp : "");

            char out[720];
            int  off = snprintf(out, sizeof(out),
                                "{\"cmd\":\"at\",\"ok\":%s,\"rsp\":\"%s\"}",
                                (rl >= 0) ? "true" : "false", esc);
            if (off > 0 && off < (int)sizeof(out))
                loc_mqtt_publish(loc_id_topic_ack(), out, off, 0);
        }
    }
#endif
    else if (strcmp(cmd, "seed") == 0)
    {
        /* AGNSS 参考坐标种子：{"cmd":"seed","lat":39.90,"lon":116.40[,"r":320,"ts":..]}
           由服务器把设备基站/WiFi 经高德解析出的 WGS-84 粗坐标下发，注入以加速首次定位。
           仅在尚未定位(fix<2)时生效，不覆盖已有真实定位(loc_agnss_inject_refloc 内部判定)。
           r/ts 仅供调试，固件只用 lat/lon。 */
        float lat = 0.0f, lon = 0.0f;
        int have = json_get_float(buf, "lat", &lat) && json_get_float(buf, "lon", &lon);
        int applied = have ? loc_agnss_inject_refloc(lat, lon) : 0;
        cmd_ack(cmd, have, applied ? ",\"applied\":true" : ",\"applied\":false");
    }
    else if (strcmp(cmd, "urltest") == 0)
    {
        /* 网络诊断：探测设备当前能否 HTTP 下载指定 URL（与 OTA 同一条数据路径），
           {"cmd":"urltest","url":"http://.../x.bin"} → 回执带 ok/code(HTTP码)/rc(httpclient码)/why(原因)。
           用于在不触发真实升级的前提下，判断"设备到底能不能连上 OTA 服务器"。 */
        char url[257] = {0};
        if (!json_get_str(buf, "url", url, sizeof(url)) || url[0] == '\0')
        {
            cmd_ack(cmd, 0, ",\"err\":\"no url\"");
        }
        else
        {
            int code = 0, rc = -1;
            char why[40] = {0};
            int ok = (loc_ota_http_probe(url, &code, &rc, why, sizeof(why)) == 0);
            char extra[96];
            snprintf(extra, sizeof(extra), ",\"code\":%d,\"rc\":%d,\"why\":\"%s\"", code, rc, why);
            cmd_ack(cmd, ok, extra);
        }
    }
    else if (strcmp(cmd, "reboot") == 0)
    {
        s_puback_seen = 0;
        cmd_ack(cmd, 1, NULL);
        wait_puback(3000);    /* 等回执 puback 发出(最多3s)再重启，避免回执丢失 */
        cm_pm_reboot();
    }
    else if (strcmp(cmd, "sleep") == 0)
    {
        /* 进入省电休眠：{"cmd":"sleep","mode":1[,"sec":300]}
           mode 1=P1在线待机 2=P2长待机 3=P3关机；sec=该次自动回睡的 RTC 唤醒周期(P1/P2)。
           仿 reboot「先 ack 再动作」，确保回执 puback 发出后再进睡(进睡后可能立即离线)。 */
        long mode = 1, sec = 0;
        json_get_int(buf, "mode", &mode);
        json_get_int(buf, "sec",  &sec);
        if (mode < 1 || mode > 3) { cmd_ack(cmd, 0, ",\"err\":\"bad mode\""); }
        else
        {
            char extra[40];
            snprintf(extra, sizeof(extra), ",\"mode\":%ld,\"sec\":%ld", mode, sec);
            s_puback_seen = 0;
            cmd_ack(cmd, 1, extra);
            wait_puback(3000);
            loc_pm_request_sleep((loc_pm_mode_e)mode, (uint32_t)(sec > 0 ? sec : 0));
        }
    }
    else if (strcmp(cmd, "wake") == 0)
    {
        /* 强制唤醒回 P0：{"cmd":"wake"} */
        loc_pm_wake("cmd");
        cmd_ack(cmd, 1, NULL);
    }
    else if (strcmp(cmd, "ota") == 0)
    {
        /* 远程固件升级(FOTA)：{"cmd":"ota","url":"https://.../app.bin","ver":"1.0.1"}
           loc_ota 用 cm_httpclient 按 URL 分块下载并经 cm_ota 写入(须为可直接访问、无重定向的地址)，
           升级期间模组会多次自动重启(数分钟)，成功后以新固件重连并在 telemetry 上报新 fw 版本。
           失败则由 fota_result_cb 记录、主循环补发失败回执。先回执 start 再触发升级。 */
        char url[257] = {0};
        char ver[32]  = {0};
        int  has_ver  = json_get_str(buf, "ver", ver, sizeof(ver));
        if (!json_get_str(buf, "url", url, sizeof(url)) || url[0] == '\0')
        {
            cmd_ack(cmd, 0, ",\"err\":\"no url\"");
        }
        else if (strncmp(url, "http://", 7) != 0 && strncmp(url, "https://", 8) != 0)
        {
            cmd_ack(cmd, 0, ",\"err\":\"bad url\"");   /* SDK 仅支持 http/https */
        }
        else if (has_ver && strcmp(ver, APP_FW_VERSION) == 0)
        {
            cmd_ack(cmd, 0, ",\"err\":\"same ver\"");   /* 版本相同，拒绝重复刷 */
        }
        else
        {
            /* 交给 cm_ota 工作线程：自己用 cm_httpclient 分块下载 → cm_ota_firmware_write 写入
               → cm_ota_upgrade 触发升级，全程通过 MQTT(cmd/ack)上报 stage/进度/错误。
               此处非阻塞、立即返回；探测可达性与容量检查都在 worker 里做(见 loc_ota.c)。
               (放弃 cm_fota 最小系统方案——其黑盒下载在本设备上一直 855 失败，
                而 cm_httpclient 实测可下(urltest 206)，cm_ota 正是走这条通路。) */
            int r = loc_ota_request(url);
            if (r == 0)
            {
                /* "已受理"作为进度上报(不带 ok)，让命令保持 sent，后续 worker 的 stage/进度能持续
                   更新到同一条命令；最终由 worker 的 rebooting(ok:true)/错误(ok:false) 收尾。
                   若带 ok:true 会被服务端当终态提前 resolve，后续进度就更新不上了。 */
                const char *q = "{\"cmd\":\"ota\",\"stage\":\"queued\"}";
                loc_mqtt_publish(loc_id_topic_ack(), q, (int)strlen(q), 0);
            }
            else
            {
                cmd_ack(cmd, 0, ",\"err\":\"ota busy\"");
            }
        }
    }
    else
    {
        cmd_ack(cmd, 0, NULL);   /* 未知命令 */
    }
}

/* 回报当前实际生效配置到 config/reported(retain=1)，供服务器对比 desired。
   连接成功后、以及每次 desired 生效后调用。 */
static void loc_report_config(void)
{
    char p[208];
    int n = snprintf(p, sizeof(p),
        "{\"ts\":%u,\"loc\":%u,\"status\":%u,\"move\":%s,\"agnss\":%u,"
        "\"pm\":%u,\"wake\":%u,\"w0\":%u,\"w1\":%u,\"log\":%u}",
        (unsigned int)loc_cfg_get_applied_ts(),
        loc_cfg_get_loc_interval(), loc_cfg_get_status_interval(),
        loc_cfg_get_move_trigger() ? "true" : "false",
        loc_cfg_get_agnss_cache(),
        loc_cfg_get_pm_profile(), loc_cfg_get_wake_period(),
        loc_cfg_get_win_start(), loc_cfg_get_win_end(),
        loc_cfg_get_log_en());
    if (n <= 0 || n >= (int)sizeof(p)) return;
    loc_mqtt_publish(loc_id_topic_config_reported(), p, n, 1);   /* retain */
}

/* 处理一条 desired 配置（主循环上下文）。ts 单调防回放：仅 ts 更大才应用。
   首次开机的基线 applied_ts=0，任何 ts>0 的 desired 都视为更新；retained 重放/旧消息被忽略。 */
static void loc_cfg_process(void)
{
    char buf[LOC_CFG_MAX];

    if (!s_cfg_pending) return;
    if (s_cmd_mtx) osMutexAcquire(s_cmd_mtx, osWaitForever);
    if (!s_cfg_pending) { if (s_cmd_mtx) osMutexRelease(s_cmd_mtx); return; }
    memcpy(buf, s_cfg_buf, sizeof(buf));
    s_cfg_pending = 0;
    if (s_cmd_mtx) osMutexRelease(s_cmd_mtx);

    long ts = 0;
    if (!json_get_int(buf, "ts", &ts) || ts <= 0)
    {
        loc_dbg_printf("[CFG] desired no/invalid ts, drop");   /* 含空 retained(清除) */
        return;
    }
    if ((uint32_t)ts <= loc_cfg_get_applied_ts())
    {
        loc_dbg_printf("[CFG] desired ts=%ld <= applied, ignore (replay)", ts);
        return;   /* retained 重放/旧消息：不写 flash、不 report */
    }

    /* 缺字段沿用当前值（支持只改一项）；越界由 apply_desired 整包拒绝 */
    long loc_s = loc_cfg_get_loc_interval();
    long sta_s = loc_cfg_get_status_interval();
    int  move  = loc_cfg_get_move_trigger();
    long agn_m = loc_cfg_get_agnss_cache();
    long pm    = loc_cfg_get_pm_profile();
    long wake  = loc_cfg_get_wake_period();
    long w0    = loc_cfg_get_win_start();
    long w1    = loc_cfg_get_win_end();
    long log_on = loc_cfg_get_log_en();
    json_get_int(buf, "loc", &loc_s);
    json_get_int(buf, "status", &sta_s);
    json_get_bool(buf, "move", &move);
    json_get_int(buf, "agnss", &agn_m);
    json_get_int(buf, "pm",   &pm);
    json_get_int(buf, "wake", &wake);
    json_get_int(buf, "w0",   &w0);
    json_get_int(buf, "w1",   &w1);
    json_get_int(buf, "log",  &log_on);

    if (loc_cfg_apply_desired(loc_s, sta_s, move, agn_m, pm, wake, w0, w1, log_on, (uint32_t)ts) == 0)
    {
        loc_dbg_set_enabled(loc_cfg_get_log_en());   /* 立即应用串口日志开关(关闭时下面这行即最后可见日志) */
        loc_dbg_printf("[CFG] applied ts=%ld loc=%ld status=%ld move=%d agnss=%ld pm=%ld wake=%ld win=%ld-%ld log=%ld",
                       ts, loc_s, sta_s, move, agn_m, pm, wake, w0, w1, log_on);
        loc_pm_set_profile((loc_pm_profile_e)pm, (uint32_t)wake, (uint16_t)w0, (uint16_t)w1);
        loc_report_config();
    }
    else
    {
        loc_dbg_printf("[CFG] desired rejected (out of range), keep current");
    }
}

/****************************************************************************
 * Private Functions
 ****************************************************************************/

/**
 * @brief 等待网络（PDP）就绪
 * @return 0-成功 -1-超时
 */
static int loc_wait_network(void)
{
    /* 网络由 loc_net 模块统一维护(SIM/APN/注册/激活)，这里等待其就绪 */
    if (loc_net_wait_ready(120))
    {
        loc_dbg_printf("[LOC] network ready");
        osDelay(1000 / 5); /* PDP 激活到可数据通信稍作等待 */
        return 0;
    }
    loc_dbg_printf("[LOC] network timeout");
    return -1;
}

/* GNSS 由 loc_diag 模块统一打开与配置，这里不再重复初始化 */

/**
 * @brief 配置SSL通道（CA证书 + 校验方式），仅在开启MQTTS时调用
 */
static void loc_ssl_init(void)
{
    uint8_t  verify   = LOC_TLS_VERIFY;
    uint16_t negotime = 60; /* TLS握手超时 60s */

    if (cm_ssl_setopt(LOC_SSL_ID, CM_SSL_PARAM_VERIFY,   &verify) != 0)
        loc_dbg_printf("[LOC] ssl set verify fail");
    if (cm_ssl_setopt(LOC_SSL_ID, CM_SSL_PARAM_NEGOTIME, &negotime) != 0)
        loc_dbg_printf("[LOC] ssl set negotime fail");

    /* 单向/双向校验时下发CA证书；不校验(0)时无需CA。证书写文件系统，失败时记录以消除
       "配置成功但握手永远失败"的诊断盲区。 */
    if (LOC_TLS_VERIFY >= 1)
    {
        if (cm_ssl_setopt(LOC_SSL_ID, CM_SSL_PARAM_CA_CERT, (void *)s_ca_cert) != 0)
            loc_dbg_printf("[LOC] ssl set CA fail");
    }
    loc_dbg_printf("[LOC] ssl init: id=%d verify=%d", LOC_SSL_ID, LOC_TLS_VERIFY);
}

/**
 * @brief 连接成功后的动作：订阅下行命令 + 发布"在线"状态
 * @details 每次（重）连成功都调用：clean_session=0 理论上保留订阅，但显式重订更稳妥。
 */
static void loc_on_connected(void)
{
    /* 订阅下行 cmd(动作命令) + config(期望配置 desired) */
    const char *topics[2] = { loc_id_topic_cmd(), loc_id_topic_config() };
    const char  qos[2]    = { 1, 1 };   /* 订阅 qos 取原始值 0/1/2（非 publish 的位移宏） */

    /* subscribe 是异步接口，即时返回值只表示请求已发出；必须等 suback 确认，否则订阅
       失败(丢包/ACL 拒绝)时会静默收不到任何下行命令(reboot/OTA/远程配置全失效)。最多重试 3 次。 */
    for (int attempt = 0; attempt < 3; attempt++)
    {
        s_suback_ok = 0;
        int ret = cm_mqtt_client_subscribe(s_mqtt_client, topics, qos, 2);
        if (ret < 0)
        {
            loc_dbg_printf("[LOC] subscribe req fail ret=%d", ret);
            osDelay(2000 / 5);
            continue;
        }
        int waited = 0;
        while (s_suback_ok == 0 && waited < 5 * (1000 / 5)) { osDelay(1); waited++; }  /* 等 ~5s */
        if (s_suback_ok == 1) { loc_dbg_printf("[LOC] subscribe ok"); break; }
        loc_dbg_printf("[LOC] subscribe unconfirmed(state=%d), retry", s_suback_ok);
        osDelay(1000 / 5);
    }

    /* 发布"在线"（retain），覆盖遗嘱留下的"离线"。presence 用布尔，SN 已在 topic 中 */
    const char *online = "{\"online\":true}";
    loc_mqtt_publish(loc_id_topic_status(), online, (int)strlen(online), 1);

    /* 回报当前实际配置，让后端立即看到设备现状（首次部署/服务器无 desired 时也有据可依）。
       若随后收到 retained desired 且 ts 更大，loc_cfg_process() 会再覆盖并重新 report。 */
    loc_report_config();
}

/**
 * @brief 创建并配置MQTT客户端，发起连接（异步）
 * @return 0-连接成功 -1-失败
 */
static int loc_mqtt_connect(void)
{
    if (s_mqtt_client == NULL)
    {
        s_mqtt_client = cm_mqtt_client_create();
        if (s_mqtt_client == NULL)
        {
            loc_dbg_printf("[LOC] mqtt create failed");
            return -1;
        }

        cm_mqtt_client_cb_t cb = {0};
        cb.connack_cb = __connack_cb;
        cb.puback_cb  = __puback_cb;
        cb.timeout_cb = __timeout_cb;
        cb.suback_cb  = __suback_cb;    /* 订阅确认 */
        cb.publish_cb = __publish_cb;   /* 下行命令 */

        int version      = 4;  /* MQTT 3.1.1 */
        int pkt_timeout  = 10; /* 发送超时 10s */
        int reconn_mode  = 0;  /* 固定间隔重连 */
        int reconn_times = 10; /* 重连次数 */
        int reconn_cycle = 10; /* 重连间隔 10s */
        int retry_times  = 3;  /* 重传 3 次 */
        int ping_cycle   = 60; /* ping 周期 60s */

        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_EVENT,        (void *)&cb);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_VERSION,      (void *)&version);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_PKT_TIMEOUT,  (void *)&pkt_timeout);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_RETRY_TIMES,  (void *)&retry_times);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_RECONN_MODE,  (void *)&reconn_mode);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_RECONN_TIMES, (void *)&reconn_times);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_RECONN_CYCLE, (void *)&reconn_cycle);
        cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_PING_CYCLE,   (void *)&ping_cycle);

        if (LOC_MQTT_USE_SSL)
        {
            int ssl_id     = LOC_SSL_ID;
            int ssl_enable = 1;
            loc_ssl_init(); /* 配置SSL通道(CA/校验) */
            cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_SSL_ID,     (void *)&ssl_id);
            cm_mqtt_client_set_opt(s_mqtt_client, CM_MQTT_OPT_SSL_ENABLE, (void *)&ssl_enable);
        }
    }

    /* 遗嘱(LWT)：异常掉线时 broker 自动发布"离线"到 status topic（retain，订阅方立即可见）。
       SN 已在 topic 中，无需 dev。 */
    static const char *WILL_MSG = "{\"online\":false}";

#if LOC_USE_DERIVED_CRED
    const char *mqtt_user = loc_cred_username(); /* "SN|IMEI" */
    const char *mqtt_pass = loc_cred_password(); /* HMAC 推导 */
#else
    const char *mqtt_user = LOC_MQTT_USERNAME;
    const char *mqtt_pass = LOC_MQTT_PASSWORD;
#endif
    cm_mqtt_connect_options_t opt = {
        .hostport         = (unsigned short)LOC_MQTT_PORT,
        .hostname         = LOC_MQTT_HOST,
        .clientid         = loc_id_dev(),
        .username         = mqtt_user,
        .password         = mqtt_pass,
        .keepalive        = (unsigned short)LOC_MQTT_KEEPALIVE,
        /* clean_session=1：不保留持久会话。省电场景下设备频繁断连/重连(P2/重启/掉电)，
           若用持久会话(0)，休眠/离线期间积压的动作命令(尤其 sleep)会在重连时被 broker
           全部回放，导致设备被旧命令反复重睡(已实测踩到)。改 1 后：动作命令只在设备
           在线时实时下发、不积压；config 是 retained，重订阅仍会补收，不受影响。 */
        .clean_session    = 1,
        .will_flag        = 1,
        .will_topic       = loc_id_topic_status(),
        .will_message     = WILL_MSG,
        .will_message_len = (int)strlen(WILL_MSG),
        .will_qos         = 1,
        .will_retain      = 1,
    };

    s_conn_state = CM_MQTT_CONN_STATE_CLIENT_SHUTDOWN;
    int ret = cm_mqtt_client_connect(s_mqtt_client, &opt);
    if (ret < 0)
    {
        loc_dbg_printf("[LOC] mqtt connect req failed: %d", ret);
        return -1;
    }

    /* 等待连接结果（最长 30s） */
    for (int i = 0; i < 30 * (1000 / 5); i++)
    {
        if (s_conn_state == CM_MQTT_CONN_STATE_SUCCESS)
        {
            loc_dbg_printf("[LOC] mqtt connected");
            /* 订阅/发上线统一由主循环的"上线边沿"处理(同时覆盖 SDK 自动重连)，此处不再调用 */
            return 0;
        }
        osDelay(1);
    }

    loc_dbg_printf("[LOC] mqtt connect timeout");
    return -1;
}

/* 上次上报的状态，用于位移/心跳判断 */
static bool     s_have_last     = false;
static float    s_last_lat      = 0.0f;
static float    s_last_lon      = 0.0f;
static uint32_t s_last_report_ts = 0;

/**
 * @brief 两点间水平距离（米），等距圆柱近似，短距离误差可忽略
 */
static float loc_distance_m(float lat1, float lon1, float lat2, float lon2)
{
    const float DEG2M  = 111320.0f;           /* 每纬度约 111.32 km */
    const float DEG2RAD = 0.01745329252f;     /* π/180，避免依赖被特性宏 gate 的 M_PI */
    float lat_avg = (lat1 + lat2) * 0.5f * DEG2RAD;
    float dx = (lon2 - lon1) * cosf(lat_avg) * DEG2M;
    float dy = (lat2 - lat1) * DEG2M;
    return sqrtf(dx * dx + dy * dy);
}

/* 【GSA统一】定位模式字符串：入参为归一化模式(0=无定位 2=2D 3=3D)，由
   loc_diag_fix_mode 产生(NMEA GSA 权威快照优先，过期回落平台 struct 判定，见 loc_diag.c)。 */
static const char *loc_fix_mode_str(int mode)
{
    return mode >= 3 ? "3d" : (mode == 2 ? "2d" : "none");
}

/**
 * @brief 组装定位JSON并发布到MQTT（含位移/心跳触发判断）
 * @return 0-已发布 -1-未发布（无定位/未连接/未触发/发布失败）
 */
static int loc_report_once(void)
{
    cm_gnss_location_info_t info = {0};
    loc_at_lock();
    int got = (cm_gnss_get_location_info(&info) == 0);
    loc_at_unlock();
    /* 【GSA统一】有效性/2d3d/星数一律走 loc_diag_fix_mode(NMEA GSA 权威快照优先，
       过期回落 struct fix>=2 判定，见 loc_diag.c)。附 (0,0) 原点坐标挡板兜底，
       防理论上的"有效但坐标未填"透传成假点。 */
    int gsa_used = 0;
    int mode = loc_diag_fix_mode(&info, got, &gsa_used);
    bool has_fix = (mode >= 2 &&
                    !(info.latitude  > -0.01f && info.latitude  < 0.01f &&
                      info.longitude > -0.01f && info.longitude < 0.01f));
    s_gnss_fix = has_fix ? mode : 0;   /* 归一化(0/2/3)，供 status(gfix)/pm/种子循环 */

    if (LOC_REPORT_ONLY_FIXED && !has_fix)
    {
        /* 附带此刻状态，便于诊断"为何不上报"：got=是否取到GNSS结构 fix=NMEA定位模式(>=2才有效)
           sat=可见星数 pm=当前档位 awake=是否在活动窗口。基站/WiFi 定位不受此分支影响(独立上报)。 */
        loc_dbg_printf("[LOC] no fix, skip report (got=%d fix=%d sat=%u pm=P%d awake=%d)",
                       got ? 1 : 0, (int)info.fix, (unsigned int)info.nsat,
                       (int)loc_pm_get_mode(), loc_pm_is_awake());
        return -1;
    }

    /* ---- 位移/心跳触发判断（间隔与开关来自 loc_cfg，可远程改）---- */
    uint32_t now      = (uint32_t)cm_rtc_get_current_time();
    uint32_t elapsed  = s_have_last ? (now - s_last_report_ts) : 0xFFFFFFFFu;
    uint32_t interval = loc_cfg_get_loc_interval();
    int      move_trig = loc_cfg_get_move_trigger();
    uint32_t idle     = (interval > LOC_IDLE_INTERVAL_S) ? interval : (uint32_t)LOC_IDLE_INTERVAL_S;
    bool     do_report;

    if (!s_have_last)
    {
        do_report = true;                       /* 首次：必报，建立基准点 */
    }
    else if (!move_trig)
    {
        do_report = (elapsed >= interval);      /* 关闭位移触发：固定间隔上报 */
    }
    else if (has_fix &&
             loc_distance_m(s_last_lat, s_last_lon, info.latitude, info.longitude) >= LOC_MOVE_DIST_M &&
             elapsed >= interval)
    {
        do_report = true;                       /* 移动：位移达标且达到上报间隔 */
    }
    else if (elapsed >= idle)
    {
        do_report = true;                       /* 静止：心跳到点 */
    }
    else
    {
        do_report = false;                      /* 既没动又没到心跳 → 不发，省流量 */
    }

    if (!do_report)
    {
        return -1;
    }

    /* 秒级时间戳，复用上面取的 now（32位至2106年，避免 newlib-nano 不支持 %llu）*/
    uint32_t ts = now; /* UTC 秒 */

    /* ag: 本次定位时 AGNSS 辅助数据(星历)是否有效 —— 1=有效(用了星历加速) 0=未用/无 */
    int ag = loc_agnss_data_valid();

    /* dev 不再放入 payload：SN 已在 topic(dev/ml307c_gc/<SN>/location)中 */
    char payload[256] = {0};
    int len = snprintf(payload, sizeof(payload),
        "{\"ts\":%u,\"fix\":\"%s\",\"lat\":%.6f,\"lon\":%.6f,"
        "\"alt\":%.1f,\"spd\":%.1f,\"cog\":%.1f,\"sat\":%d,\"hdop\":%.1f,\"ag\":%s}",
        (unsigned int)ts,
        loc_fix_mode_str(mode),   /* 定位模式：none/2d/3d(GSA 权威，回落 struct) */
        info.latitude,
        info.longitude,
        info.altitude,
        info.spkm,   /* 水平速度 km/h */
        info.cog,    /* 航向角 度    */
        gsa_used,    /* 参与定位卫星数(GSA 各星座聚合；回落时=struct nsat) */
        info.hdop,
        ag ? "true" : "false");   /* AGNSS 星历是否有效 */

    if (len <= 0 || len >= (int)sizeof(payload))
    {
        loc_dbg_printf("[LOC] payload build error");
        return -1;
    }

    /* 更新基准点与时间（用于位移/心跳节流）。仅有定位时才更新参考坐标。 */
    if (has_fix)
    {
        s_last_lat = info.latitude;
        s_last_lon = info.longitude;
    }
    s_last_report_ts = now;
    s_have_last      = true;

    /* 在线直发；离线/发送失败则直接丢弃（无闪存缓存，避免磨损 flash）。 */
    if (loc_mqtt_is_connected() &&
        loc_mqtt_publish(loc_id_topic_location(), payload, len, 0) == 0)
    {
        loc_dbg_printf("[LOC] publish: %s", payload);
        return 0;
    }

    loc_dbg_printf("[LOC] offline/send-fail, drop point");
    return -1;
}

/**
 * @brief 主任务
 */
static void loc_mqtt_task(void *arg)
{
    (void)arg;

    /* 1. 等待网络 */
    while (loc_wait_network() != 0)
    {
        osDelay(5000 / 5); /* 失败后 5s 重试 */
    }

    /* 2. 首次连接MQTT */
    while (loc_mqtt_connect() != 0)
    {
        osDelay(10000 / 5); /* 失败后 10s 重试 */
    }

    /* 4. 周期采点 + 断线兜底重连
     *    - "上线边沿"(首连/SDK自动重连/主动重连 统一处理)：重订阅 cmd + 重发 retained 上线；
     *    - SDK 内置自动重连(RECONNECTING)期间不阻塞，照常采点；
     *    - 仅当 SDK 放弃(DISCONNECTED)才主动重连，失败按指数退避(封顶60s)避免重连风暴。 */
    bool     prev_conn = false;
    uint32_t backoff_s = 5;
    /* 冷启动 LBS 种子调度：seed_tries 剩余请求次数，seed_wait 距下次请求的倒计时(tick≈1s) */
    int      seed_tries = LOC_SEED_BOOT_TRIES;
    int      seed_wait  = LOC_SEED_FIRST_WAIT_S;
    while (1)
    {
        bool conn = loc_mqtt_is_connected();

        if (conn && !prev_conn)
            loc_on_connected();       /* 上线边沿：重订阅 cmd + 重发 {"online":true} */
        prev_conn = conn;

        if (conn)
        {
            backoff_s = 5;            /* 连接正常，复位退避 */
            if (s_fota_err)          /* 上报上次 FOTA 失败(重启回大系统后 SDK 回调置位) */
            {
                char extra[24];
                snprintf(extra, sizeof(extra), ",\"err\":%d", s_fota_err);
                cmd_ack("ota", 0, extra);
                s_fota_err = 0;
            }
            loc_cmd_process();        /* 处理下行动作命令 */
            loc_cfg_process();        /* 处理下行 desired 配置 */

            /* 冷启动种子：未定位时周期发一次基站原始数据，让服务器解析并回传 seed。
               s_gnss_fix 由每 tick 的 loc_report_once() 刷新(可能滞后一 tick，无碍)。 */
            if (s_gnss_fix >= 2)
            {
                seed_tries = 0;                          /* 已定位，无需再要种子 */
            }
            else if (seed_tries > 0)
            {
                if (seed_wait > 0)
                {
                    seed_wait--;
                }
                else
                {
                    /* 空 req → 走服务器自动兜底 LBS 路径(见 ingest onLocinfo) */
                    if (loc_locaux_report_cells(NULL) > 0) seed_tries--;
                    seed_wait = LOC_SEED_BOOT_S;
                }
            }
        }
        else if (cm_mqtt_client_get_state(s_mqtt_client) == CM_MQTT_STATE_DISCONNECTED)
        {
            loc_dbg_printf("[LOC] disconnected, reconnect...");
            if (loc_mqtt_connect() != 0)   /* 阻塞至多 30s */
            {
                loc_dbg_printf("[LOC] reconnect fail, backoff %us", (unsigned int)backoff_s);
                for (uint32_t i = 0; i < backoff_s; i++)
                {
                    loc_report_once();      /* 退避期间继续采点(离线即丢，仅维持节流时序) */
                    osDelay(1000 / 5);
                }
                backoff_s = (backoff_s < 60) ? backoff_s * 2 : 60;
                continue;
            }
            backoff_s = 5;
        }
        /* else: RECONNECTING —— 不阻塞，照常采点等 SDK 自连 */

        loc_report_once();            /* 采点：在线直发，离线丢弃 */

        /* 节奏门：P0/活动窗口内 = osDelay(LOC_TICK_S)照常采点；休眠且窗口关则 park 到下个唤醒窗口。 */
        loc_pm_wait_window(PM_T_MQTT, LOC_TICK_S);
    }
}

/****************************************************************************
 * Public Functions
 ****************************************************************************/
int loc_mqtt_is_connected(void)
{
    return (s_mqtt_client != NULL &&
            cm_mqtt_client_get_state(s_mqtt_client) == CM_MQTT_STATE_CONNECTED) ? 1 : 0;
}

int loc_mqtt_publish(const char *topic, const char *payload, int len, int retain)
{
    if (!loc_mqtt_is_connected()) return -1;

    char flags = LOC_PUBLISH_QOS | (retain ? CM_MQTT_RETAIN_1 : CM_MQTT_RETAIN_0);
    int ret = cm_mqtt_client_publish(s_mqtt_client, topic, payload, len, flags);
    /* cm_mqtt.h：成功返回 publish 长度(>0)，失败返回负错误码；0 亦属异常。
       与官方示例(0 >= ret 判错)对齐，把 0 也视作失败。 */
    return (ret <= 0) ? -1 : 0;
}

int loc_mqtt_start(void)
{
    if (s_loc_task != NULL)
    {
        return 0; /* 已启动 */
    }

    if (s_cmd_mtx == NULL)
    {
        s_cmd_mtx = osMutexNew(NULL);   /* 保护下行命令缓冲 */
    }

    /* 尽早注册 FOTA 结果回调：捕获升级失败(含重启回大系统后的 SDK 回调) */
    cm_fota_res_callback_register(fota_result_cb);

    osThreadAttr_t attr = {0};
    attr.name       = "mqtt";
    attr.stack_size = 10 * 1024;
    attr.priority   = osPriorityNormal;

    s_loc_task = osThreadNew((osThreadFunc_t)loc_mqtt_task, NULL, &attr);
    if (s_loc_task == NULL)
    {
        loc_dbg_printf("[LOC] create task failed");
        return -1;
    }
    return 0;
}

/* ---- 供 loc_pm 的 P2 断连/复连（消灭/恢复 keepalive）---- */
void loc_mqtt_net_suspend(void)
{
    if (s_mqtt_client != NULL)
    {
        loc_dbg_printf("[LOC] mqtt suspend (P2)");
        cm_mqtt_client_disconnect(s_mqtt_client);   /* 保留 client 对象，可再 connect */
        s_conn_state = CM_MQTT_CONN_STATE_CLIENT_SHUTDOWN;
    }
}

void loc_mqtt_net_resume(void)
{
    if (s_mqtt_client == NULL) return;
    if (loc_mqtt_is_connected()) return;
    loc_dbg_printf("[LOC] mqtt resume (P2 wake)");
    if (loc_mqtt_connect() == 0)     /* 阻塞至多 30s 重连 */
        loc_on_connected();          /* 重订阅 cmd/config + 发上线 */
}
