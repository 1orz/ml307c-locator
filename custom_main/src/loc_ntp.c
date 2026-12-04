/**
 * @file    loc_ntp.c
 * @brief   NTP 网络校时：多公共服务器互备 + 每 1h 强制同步
 *
 * - 服务器互备：ntp.aliyun.com / ntp.tuna.tsinghua.edu.cn / cn.pool.ntp.org，
 *   逐个尝试，任一成功即止（NTP 走 UDP，公共服务器偶发失败属正常）。
 * - 时区固定 0(UTC)：使 cm_rtc_get_current_time() 返回 UTC，与各上报 ts 语义一致。
 * - 节奏：成功后 1h 再强制同步一次；失败则 60s 后重试。
 * - 依赖：底层用 asocket/async_dns，需网络(PDP)就绪后再同步。
 */
#include <stdint.h>
#include <stdbool.h>

#include "cm_os.h"
#include "cm_ntp.h"
#include "cm_rtc.h"

#include "loc_ntp.h"
#include "loc_net.h"
#include "loc_dbg.h"
#include "loc_pm.h"

#define NTP_RESYNC_S      3600      /* 成功后强制重同步周期(s) */
#define NTP_RETRY_S       60        /* 失败重试间隔(s) */
#define NTP_TIMEOUT_MS    6000      /* 单次同步超时(ms) */

static const char *const s_servers[] = {
    "ntp.aliyun.com",
    "ntp.tuna.tsinghua.edu.cn",
    "cn.pool.ntp.org",
};
#define NTP_SERVER_NUM  (int)(sizeof(s_servers) / sizeof(s_servers[0]))

static volatile int s_time_ok = 0;

/* cm_ntp_sync() 是异步接口：它只负责“启动”，真正成败经回调上报。用信号量等回调，
   把“启动成功”与“真正同步成功”区分开——否则失败也被当成功，会 1h 不重试、且多
   服务器互备永不切换（原实现只有 sync 返回 -1 才换下一个，而正常启动都返回 0）。 */
static osSemaphoreId_t s_ntp_sem   = NULL;
static volatile int    s_last_sync = 0;   /* 最近一次回调结果：1=SYNC_OK 0=失败 */

int loc_ntp_time_ok(void) { return s_time_ok; }

static void ntp_cb(cm_ntp_event_e event, void *event_param, void *cb_param)
{
    const char *srv = (const char *)cb_param;
    if (event == CM_NTP_EVENT_SYNC_OK)
    {
        s_time_ok   = 1;
        s_last_sync = 1;
        loc_dbg_printf("[NTP] sync ok via %s: %s", srv ? srv : "?", (char *)event_param);
    }
    else if (event == CM_NTP_EVENT_SETTIME_FAIL)
    {
        s_last_sync = 0;   /* 取到时间但写 RTC 失败，视为本次失败，换服务器/重试 */
        loc_dbg_printf("[NTP] got time but set RTC fail (%s)", srv ? srv : "?");
    }
    else
    {
        s_last_sync = 0;
        loc_dbg_printf("[NTP] sync fail via %s", srv ? srv : "?");
    }
    if (s_ntp_sem) osSemaphoreRelease(s_ntp_sem);
}

/* 设置一次性参数（端口/超时/DNS优先/写RTC/回调） */
static void ntp_apply_static_cfg(void)
{
    uint16_t port      = 123;
    uint32_t timeout   = NTP_TIMEOUT_MS;
    uint32_t dns_prio  = 1;     /* 域名优先解析 v4 */
    bool     set_rtc   = 1;     /* 同步到系统 RTC */

    cm_ntp_set_cfg(CM_NTP_CFG_PORT,    &port);
    cm_ntp_set_cfg(CM_NTP_CFG_TIMEOUT, &timeout);
    cm_ntp_set_cfg(CM_NTP_CFG_DNS,     &dns_prio);
    cm_ntp_set_cfg(CM_NTP_CFG_SET_RTC, &set_rtc);
    cm_ntp_set_cfg(CM_NTP_CFG_CB,      (void *)ntp_cb);
}

/* 设置一项配置，失败(如“服务进行中不可设置”)时短延时重试几次。返回 0 成功。 */
static int ntp_cfg_retry(cm_ntp_cfg_type_e type, void *value)
{
    for (int k = 0; k < 5; k++)
    {
        if (cm_ntp_set_cfg(type, value) == 0) return 0;
        osDelay(100 / 5);   /* 上一轮 work_flag 经 eloop 异步清零，稍等再试 */
    }
    return -1;
}

/* 逐个服务器尝试一次并等待回调判定真实成败，任一 SYNC_OK 返回 0 */
static int ntp_sync_try_all(void)
{
    for (int i = 0; i < NTP_SERVER_NUM; i++)
    {
        if (ntp_cfg_retry(CM_NTP_CFG_SERVER,   (void *)s_servers[i]) != 0 ||
            ntp_cfg_retry(CM_NTP_CFG_CB_PARAM, (void *)s_servers[i]) != 0)
        {
            loc_dbg_printf("[NTP] set cfg busy, skip %s", s_servers[i]);
            continue;
        }

        /* 清掉上一轮迟到回调可能留下的陈旧信号 */
        if (s_ntp_sem) while (osSemaphoreAcquire(s_ntp_sem, 0) == osOK) { }
        s_last_sync = 0;

        loc_dbg_printf("[NTP] try %s ...", s_servers[i]);
        if (cm_ntp_sync() != 0)
        {
            continue;   /* 启动失败(忙)，换下一个服务器 */
        }

        /* 等回调给出真实结果（超时窗口 = NTP 超时 + 2s 余量） */
        if (s_ntp_sem &&
            osSemaphoreAcquire(s_ntp_sem, (NTP_TIMEOUT_MS + 2000) / 5) == osOK &&
            s_last_sync == 1)
        {
            return 0;   /* 真正同步成功（回调里已置 s_time_ok） */
        }
    }
    return -1;
}

static void loc_ntp_task(void *arg)
{
    (void)arg;

    /* 等网络就绪（NTP 依赖数据链路） */
    loc_net_wait_ready(120);

    /* 固定时区 UTC，保证 RTC=UTC，与上报 ts 一致 */
    cm_rtc_set_timezone(0);

    ntp_apply_static_cfg();

    while (1)
    {
        int ok = (ntp_sync_try_all() == 0);
        uint32_t wait_s = ok ? NTP_RESYNC_S : NTP_RETRY_S;   /* 成功1h，失败60s */

        loc_pm_pace_bg(PM_T_NTP, wait_s);   /* P0 等价原分片总睡；休眠 park 到回 P0 */
    }
}

void loc_ntp_start(void)
{
    if (s_ntp_sem == NULL)
        s_ntp_sem = osSemaphoreNew(1, 0, NULL);

    osThreadAttr_t attr = {0};
    attr.name       = "ntp";
    attr.stack_size = 4 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_ntp_task, NULL, &attr);
}
