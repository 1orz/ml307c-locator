/**
 * @file    loc_locaux.c
 * @brief   辅助定位：基站(cell)信息 + WiFi 扫描（纯 SDK，无 cm_lbs/无 key）
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>
#include <stdio.h>

#include "cm_os.h"
#include "cm_rtc.h"
#include "cm_modem.h"
#include "cm_modem_info.h"
#include "cm_wifiscan.h"
#include "cm_gnss.h"

#include "loc_locaux.h"
#include "loc_mqtt.h"
#include "loc_id.h"
#include "loc_net.h"
#include "loc_at.h"
#include "loc_dbg.h"
#include "loc_diag.h"   /* loc_diag_fix_mode: GSA 权威定位模式(【GSA统一】) */

/****************************************************************************
 * 配置
 ****************************************************************************/
#define TICKS_PER_S          (1000 / 5)

#define LOC_CELL_MAX         7      /* 取驻留+邻区，最多 7 个(API 上限 16) */

/* WiFi 扫描方式（依据《ML307C WiFi-SCAN 开发指导手册》V1.0.0）：
   官方示例只调 cm_wifiscan_cfg + cm_wifiscan_start，并不要求关射频；priority 参数
   （LTE 优先 / WiFi 优先）本就是给 LTE/WiFi 共存用的。手册“注意事项”仅两条硬约束：
   ①切换 CFUN 过程中禁止扫描；②注网等非 IDLE 态成功率较低。
     1 = 在线共存扫描(推荐)：不关射频、不掉线，LTE 优先在空闲间隙扫，结果走实时连接
         立即上报——省去关射频后重新注网(≤120s)+MQTT 重连(≤60s)的巨大耗时，快得多。
     0 = 离线扫描(回退)：CFUN=5 关蜂窝射频再扫，AP 可能更全但会掉线且慢。 */
#define LOC_WIFI_ONLINE_SCAN 1

#define LOC_WIFI_ROUND       2      /* 扫描轮次 1~3（在线共存 2 轮兼顾速度/覆盖） */
#define LOC_WIFI_MAXCNT      8      /* 期望上报 AP 数 4~30（够 AMap 解算即可，达到即提前上报） */
#define LOC_WIFI_TIMEOUT_S   15     /* 扫描超时 5~60s */
#define LOC_WIFI_SETTLE_S    2      /* (仅离线) CFUN=5 后等待射频稳定 */
#define LOC_WIFI_WAIT_NET_S  120    /* (仅离线) 扫描后等网络恢复 */
#define LOC_WIFI_WAIT_MQTT_S 60     /* 等 MQTT (重)连后再发结果 */

/****************************************************************************
 * Private Data
 ****************************************************************************/
static osSemaphoreId_t s_req      = NULL;   /* 请求扫描信号(命令->worker) */
static osSemaphoreId_t s_scandone = NULL;   /* 扫描完成信号(回调->worker) */
static volatile int    s_busy     = 0;      /* worker 是否正在执行扫描 */

static cm_wifi_scan_info_t s_wifi = {0};    /* 回调拷贝的扫描结果(worker 读取) */
static char s_wifi_req[33] = {0};           /* 本次 WiFi 请求随机码(命令->worker) */

/* 构造 locinfo 的 req 片段（以逗号开头，如 ,"req":"abc123"）。
   防御性地仅保留字母数字(服务器侧本就是 [A-Za-z0-9]{16})，无需 JSON 转义。
   req 为 NULL/空时输出空串。 */
static void req_seg(char *dst, int sz, const char *req)
{
    dst[0] = '\0';
    if (!req || !req[0]) return;
    char clean[33];
    int  j = 0;
    for (int i = 0; req[i] && j < (int)sizeof(clean) - 1; i++)
    {
        char c = req[i];
        if ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'))
            clean[j++] = c;
    }
    clean[j] = '\0';
    if (j > 0) snprintf(dst, sz, ",\"req\":\"%s\"", clean);
}

/****************************************************************************
 * 基站信息（同步）
 ****************************************************************************/
/* 拷贝 mcc/mnc 这类数字串，仅保留前导数字，保证 JSON 干净 */
static void copy_digits(char *dst, const uint8_t *src, int max)
{
    int i = 0;
    for (; i < max && src[i] >= '0' && src[i] <= '9'; i++) dst[i] = (char)src[i];
    dst[i] = '\0';
}

/* 当前 GPS 快照片段(以逗号开头)，便于服务器把 cell/wifi/gps 三源按时间对齐。
   【GSA统一】有效定位(loc_diag_fix_mode>=2，GSA 权威快照优先)才带 glat/glon。
   dst 建议 >=80 字节。 */
static void gps_snippet(char *dst, int sz)
{
    cm_gnss_location_info_t gi = {0};
    loc_at_lock();
    int got = (cm_gnss_get_location_info(&gi) == 0);
    loc_at_unlock();

    int used = 0;
    int mode = loc_diag_fix_mode(&gi, got, &used);
    /* 【GSA统一】(0,0) 原点挡板(与 loc_report_once 同款)：GSA 快照与 struct 坐标是
       两个数据源，got=0/坐标未填时 gi 全零——不得把 (0,0) 配着"已定位"透传成假点。 */
    int coord_ok = !(gi.latitude  > -0.01f && gi.latitude  < 0.01f &&
                     gi.longitude > -0.01f && gi.longitude < 0.01f);
    if (mode >= 2 && coord_ok)
        snprintf(dst, sz, ",\"gfix\":\"%s\",\"gsat\":%d,\"glat\":%.6f,\"glon\":%.6f",
                 mode >= 3 ? "3d" : "2d", used, gi.latitude, gi.longitude);
    else
        snprintf(dst, sz, ",\"gfix\":\"none\",\"gsat\":%d", used);
}

int loc_locaux_report_cells(const char *req)
{
    if (!loc_mqtt_is_connected()) return -1;

    cm_cell_info_t cells[LOC_CELL_MAX];
    memset(cells, 0, sizeof(cells));

    loc_at_lock();
    int n = cm_modem_info_cell(cells, LOC_CELL_MAX);
    loc_at_unlock();
    if (n <= 0) { loc_dbg_printf("[AUX] cell info none (%d)", n); return -1; }
    if (n > LOC_CELL_MAX) n = LOC_CELL_MAX;

    uint32_t ts = (uint32_t)cm_rtc_get_current_time();

    char gps[80];
    gps_snippet(gps, sizeof(gps));

    char rq[48];
    req_seg(rq, sizeof(rq), req);

    char buf[1024];
    int  off = snprintf(buf, sizeof(buf),
                        "{\"src\":\"cell\",\"ts\":%u%s%s,\"n\":%d,\"cells\":[",
                        (unsigned int)ts, gps, rq, n);

    for (int i = 0; i < n && off > 0 && off < (int)sizeof(buf) - 160; i++)
    {
        char mcc[9], mnc[9];
        copy_digits(mcc, cells[i].mcc, 8);
        copy_digits(mnc, cells[i].mnc, 8);
        /* MNC 补齐到至少 2 位(MCC 460 的 MNC 均为 2 位)，如 "0"->"00" "8"->"08" */
        if (mnc[0] != '\0' && mnc[1] == '\0') { mnc[1] = mnc[0]; mnc[0] = '0'; mnc[2] = '\0'; }

        int w = snprintf(buf + off, sizeof(buf) - off,
            "%s{\"pri\":%s,\"mcc\":\"%s\",\"mnc\":\"%s\",\"tac\":%u,\"cid\":%u,"
            "\"pci\":%u,\"rsrp\":%d,\"rssi\":%d}",
            i ? "," : "",
            cells[i].primary_cell ? "true" : "false",
            mcc, mnc,
            (unsigned int)cells[i].tac,
            (unsigned int)cells[i].cid,
            (unsigned int)cells[i].pci,
            (int)cells[i].rsrp - 140,   /* 整数 dBm */
            (int)cells[i].rssi - 111);
        if (w <= 0) break;
        off += w;
    }

    if (off > 0 && off < (int)sizeof(buf) - 3)
    {
        off += snprintf(buf + off, sizeof(buf) - off, "]}");
        loc_mqtt_publish(loc_id_topic_locinfo(), buf, off, 1);  /* retain:订阅即见最后一次 */
        loc_dbg_printf("[AUX] cells published n=%d %dB", n, off);
        return n;
    }
    return -1;
}

/****************************************************************************
 * WiFi 扫描（异步 worker）
 ****************************************************************************/
static void wifi_cb(cm_wifi_scan_info_t *param, void *user)
{
    (void)user;
    if (param) memcpy(&s_wifi, param, sizeof(s_wifi));
    else       s_wifi.bssid_number = 0;
    if (s_scandone) osSemaphoreRelease(s_scandone);
}

static void wifi_publish(void)
{
    uint32_t ts = (uint32_t)cm_rtc_get_current_time();
    int cnt = s_wifi.bssid_number;
    if (cnt > MAX_BSSID_NUM_TOTAL) cnt = MAX_BSSID_NUM_TOTAL;

    char gps[80];
    gps_snippet(gps, sizeof(gps));

    char rq[48];
    req_seg(rq, sizeof(rq), s_wifi_req);

    char buf[1024];
    int  off = snprintf(buf, sizeof(buf),
                        "{\"src\":\"wifi\",\"ts\":%u%s%s,\"n\":%d,\"aps\":[",
                        (unsigned int)ts, gps, rq, cnt);

    for (int i = 0; i < cnt && off > 0 && off < (int)sizeof(buf) - 60; i++)
    {
        const uint8_t *m = s_wifi.channel_cell_list[i].bssid;
        int w = snprintf(buf + off, sizeof(buf) - off,
            "%s{\"mac\":\"%02X%02X%02X%02X%02X%02X\",\"rssi\":%d,\"ch\":%u}",
            i ? "," : "",
            m[0], m[1], m[2], m[3], m[4], m[5],
            (int)s_wifi.channel_cell_list[i].rssi,
            (unsigned int)s_wifi.channel_cell_list[i].channel_number);
        if (w <= 0) break;
        off += w;
    }

    if (off > 0 && off < (int)sizeof(buf) - 3)
    {
        off += snprintf(buf + off, sizeof(buf) - off, "]}");
        loc_mqtt_publish(loc_id_topic_locinfo(), buf, off, 1);  /* retain:订阅即见最后一次 */
        loc_dbg_printf("[AUX] wifi published n=%d %dB", cnt, off);
    }
}

/* 配置扫描参数（两种方式共用；priority 区分在线共存/离线独占）。返回 0 成功。 */
static int wifiscan_apply_cfg(uint8_t prio)
{
    uint8_t round = LOC_WIFI_ROUND, maxc = LOC_WIFI_MAXCNT, tmo = LOC_WIFI_TIMEOUT_S;
    int rc = 0;
    rc |= cm_wifiscan_cfg(CM_WIFI_SCAN_CFG_ROUND,     &round);
    rc |= cm_wifiscan_cfg(CM_WIFI_SCAN_CFG_MAX_COUNT, &maxc);
    rc |= cm_wifiscan_cfg(CM_WIFI_SCAN_CFG_TIMEOUT,   &tmo);
    rc |= cm_wifiscan_cfg(CM_WIFI_SCAN_CFG_PRIORITY,  &prio);
    if (rc != 0) loc_dbg_printf("[AUX] wifiscan cfg fail");
    return rc ? -1 : 0;
}

/* 启动一次扫描并等待完成（结果落在 s_wifi，回调置信号）。 */
static void wifiscan_run(void)
{
    s_wifi.bssid_number = 0;
    while (s_scandone && osSemaphoreAcquire(s_scandone, 0) == osOK) { } /* 清陈旧信号 */
    int r = cm_wifiscan_start((cm_wifiscan_callback_t)wifi_cb, NULL);
    loc_dbg_printf("[AUX] wifiscan_start ret=%d", r);
    if (r != 0) { cm_wifiscan_stop(); return; }

    if (s_scandone &&
        osSemaphoreAcquire(s_scandone, (LOC_WIFI_TIMEOUT_S + 10) * TICKS_PER_S) != osOK)
    {
        /* 超时未等到完成回调：主动停止，并把结果清零丢弃——否则迟到回调会与
           wifi_publish/下一轮扫描并发写 s_wifi 造成数据竞态。 */
        cm_wifiscan_stop();
        osDelay(500 / 5);                                                /* 给底层收尾 */
        while (s_scandone && osSemaphoreAcquire(s_scandone, 0) == osOK) { }
        s_wifi.bssid_number = 0;
        loc_dbg_printf("[AUX] wifiscan timeout, dropped");
    }
}

/* 等 MQTT (重)连后上报本次结果；超时则丢弃。 */
static void wifiscan_publish_when_online(void)
{
    for (int i = 0; i <= LOC_WIFI_WAIT_MQTT_S; i++)
    {
        if (loc_mqtt_is_connected()) { wifi_publish(); return; }
        osDelay(TICKS_PER_S);
    }
    loc_dbg_printf("[AUX] mqtt not connected, drop wifi result");
}

static void do_wifiscan(void)
{
#if LOC_WIFI_ONLINE_SCAN
    /* 在线共存：不关射频、不掉线。LTE 优先 → 模组在空闲间隙扫 WiFi，扫完直接经实时
       连接上报，省掉关射频后的重新注网 + MQTT 重连，速度快得多。 */
    loc_dbg_printf("[AUX] wifiscan begin (online, LTE-priority)");
    if (wifiscan_apply_cfg(CM_WIFI_SCAN_LTE_HIGH) != 0)
        loc_dbg_printf("[AUX] cfg failed, scan with defaults");
    /* 在线共存扫描常落在 RRC ACTIVE 态、成功率偏低；AP 数不足高德解算下限(2)时重试几次 */
    for (int attempt = 0; attempt < 3; attempt++)
    {
        wifiscan_run();
        loc_dbg_printf("[AUX] wifiscan got %d ap (online, try %d)", s_wifi.bssid_number, attempt + 1);
        if (s_wifi.bssid_number >= 2) break;
        osDelay(5000 / 5);            /* 间隔 5s 等 RRC 释放进 IDLE 间隙 */
    }
    wifiscan_publish_when_online();
#else
    /* 离线回退：CFUN=5 关蜂窝射频后独占扫描（AP 可能更全，但会掉线且慢）。 */
    loc_dbg_printf("[AUX] wifiscan begin (offline, will drop net)");
    loc_net_set_maintenance(true);
    loc_at_lock();
    int rc5 = cm_modem_set_cfun(5);   /* CFUN=5：关射频但保留 SIM */
    loc_at_unlock();
    if (rc5 != 0)
    {
        /* 关射频失败：绝不在射频开启态下以 WIFI 独占优先级扫描，直接放弃本次并恢复 */
        loc_dbg_printf("[AUX] CFUN=5 fail(%d), abort offline scan", rc5);
        loc_net_set_maintenance(false);
        return;
    }
    for (int i = 0; i < LOC_WIFI_SETTLE_S; i++) osDelay(TICKS_PER_S);

    if (wifiscan_apply_cfg(CM_WIFI_SCAN_WIFI_HIGH) != 0)
        loc_dbg_printf("[AUX] cfg failed, scan with defaults");
    wifiscan_run();

    loc_at_lock();
    if (cm_modem_set_cfun(1) != 0)     /* 恢复射频；失败时 loc_net 监测环会兜底重置 */
        loc_dbg_printf("[AUX] CFUN=1 restore fail");
    loc_at_unlock();
    loc_net_set_maintenance(false);    /* loc_net 恢复，自动重新注册/激活 */
    loc_dbg_printf("[AUX] wifiscan got %d ap, restoring net...", s_wifi.bssid_number);

    loc_net_wait_ready(LOC_WIFI_WAIT_NET_S);
    wifiscan_publish_when_online();
#endif
}

static void loc_locaux_task(void *arg)
{
    (void)arg;
    while (1)
    {
        if (s_req) osSemaphoreAcquire(s_req, osWaitForever);
        s_busy = 1;
        do_wifiscan();
        s_busy = 0;
    }
}

/****************************************************************************
 * Public
 ****************************************************************************/
int loc_locaux_request_wifi(const char *req)
{
    if (s_busy) return -1;             /* 正在扫描，拒绝并发请求 */
    /* 记下本次请求随机码，worker 扫描完成后回带到 locinfo（无 req 则清空） */
    if (req && req[0]) { strncpy(s_wifi_req, req, sizeof(s_wifi_req) - 1); s_wifi_req[sizeof(s_wifi_req) - 1] = '\0'; }
    else               { s_wifi_req[0] = '\0'; }
    if (s_req)  osSemaphoreRelease(s_req);
    return 0;
}

void loc_locaux_start(void)
{
    if (s_req == NULL)      s_req      = osSemaphoreNew(1, 0, NULL);
    if (s_scandone == NULL) s_scandone = osSemaphoreNew(1, 0, NULL);

    osThreadAttr_t attr = {0};
    attr.name       = "laux";
    attr.stack_size = 6 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_locaux_task, NULL, &attr);
}
