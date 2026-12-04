/**
 * @file    loc_pm.c
 * @brief   省电模式(P0-P3)状态机 + 多源唤醒 + 周期任务协作式静默门
 *
 * 设计要点（依据 ML307C 低功耗调研，见 memory/文档）：
 *  - 模组无主动"进睡眠"API：全部任务退出运行态(阻塞) + 无 work_lock + 无 USB 时自动进 LP。
 *    故休眠 = 各周期任务 park + cm_pm_work_unlock；唤醒 = 事件到达后 cm_pm_work_lock。
 *  - work_lock/unlock 非幂等：本模块用计数封装 pm_lock/pm_unlock 统一管理，其它模块不得直接调。
 *  - 所有唤醒源(RTC/短信URC/来电URC/电源键)回调内禁阻塞/打印：只置标志 + 释放 s_wake，
 *    真正业务在 PM 线程处理。
 *  - cm_pm_init 的 cb_enter/cb_exit 在休眠期被反复触发、不能放业务，此处留空(仅计数)。
 *  - RTC 闹钟仅在开机态(含休眠)有效，不能关机态定时开机 → P3 只能电源键唤醒。
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>

#include "cm_os.h"
#include "cm_pm.h"
#include "cm_rtc.h"
#include "cm_gnss.h"
#include "cm_virt_at.h"

#include "loc_pm.h"
#include "loc_mqtt.h"
#include "loc_diag.h"
#include "loc_cfg.h"
#include "loc_locaux.h"
#include "loc_at.h"
#include "loc_dbg.h"

/****************************************************************************
 * 可调参数
 ****************************************************************************/
#define PM_ACQUIRE_S        180     /* 强制汇报的采集窗口上限(s)=定位超时：3min 内拿不到 GPS 就带着已有结果回睡 */
#define PM_ACQUIRE_MIN_S    45      /* 采集窗口下限(s)：即便很快拿到 GPS，也至少留够时间让基站/WiFi 也上报 */
#define PM_WAKE_HOLD_S      120     /* 手动唤醒(短信/来电/电源键/wake)后保持 P0 的时长(s) */
#define PM_BOOT_GRACE_S     120     /* 开机后先 P0 停留(连网+首报)再按 profile 休眠(s) */
#define PM_DUTY_MIN_S       180     /* 汇报周期下限(s)=3min */
#define PM_DUTY_DEFAULT_S   1800    /* 汇报周期默认(s)=30min */
#define PM_FIX_SETTLE_S     3       /* 开 GNSS 后到开始采点的稳定等待(s) */

/* 电源键手动唤醒(预留)：1=注册 PWRKEY 回调，按键即唤醒到 P0。
   ⚠ 注册后长按 PWRKEY 不再硬件自动关机(变为仅回调)；如需保留按键关机能力，
   置 0 或在回调里按住时长自行触发 loc_pm_request_sleep(LOC_PM_P3,0)。
   目前硬件按键未接线，本开关默认开启作为软件侧预留实现。 */
#define PM_POWERKEY_WAKE_EN 1

/* RTC 闹钟触发类型(PM 线程据此决定动作) */
typedef enum {
    RTC_NONE = 0,
    RTC_REPORT,    /* 占空比：到点开上报窗口 */
    RTC_WIN_START, /* 时段：进入休眠时段 */
    RTC_WIN_END,   /* 时段：休眠时段结束 → 回 P0 */
    RTC_HOLD_END,  /* 手动唤醒保持到期 → 回休息策略 */
} rtc_kind_e;

/* 待处理请求类型 */
typedef enum { REQ_NONE = 0, REQ_SLEEP, REQ_WAKE, REQ_PROFILE } req_kind_e;

/****************************************************************************
 * 状态
 ****************************************************************************/
static volatile loc_pm_mode_e s_mode = LOC_PM_P0;   /* 当前档位(仅 PM 线程写) */
static volatile int           s_window_open = 0;    /* 上报/活动窗口是否开(门放行) */

/* 静止策略(持久 profile；由 loc_cfg 经 loc_pm_set_profile 设置) */
static volatile loc_pm_profile_e s_prof     = LOC_PM_PROF_ALWAYS;
static volatile uint32_t         s_period_s  = PM_DUTY_DEFAULT_S;
static volatile uint16_t         s_win0      = 0;   /* 休眠时段起(分钟/日, UTC) */
static volatile uint16_t         s_win1      = 0;   /* 休眠时段止(分钟/日, UTC) */

/* 唤醒事件标志(回调置位, PM 线程读清) */
static volatile int       s_ev_wake = 0;   /* 手动唤醒(URC/电源键/wake 命令) */
static const char * volatile s_wake_why = "?";   /* 最近一次手动唤醒原因(sms/call/powerkey/cmd)，供唤醒日志 */
static volatile rtc_kind_e s_rtc_kind = RTC_NONE;
static volatile int       s_ev_rtc  = 0;

/* 请求邮箱(cmd/config 线程写, PM 线程读) */
static osMutexId_t     s_mtx     = NULL;
static volatile req_kind_e s_req_kind = REQ_NONE;
static loc_pm_mode_e   s_req_mode  = LOC_PM_P0;
static uint32_t        s_req_period = 0;
static loc_pm_profile_e s_req_prof  = LOC_PM_PROF_ALWAYS;
static uint32_t        s_req_win0  = 0, s_req_win1 = 0, s_req_pperiod = 0;

static osSemaphoreId_t s_wake = NULL;               /* PM 线程唤醒信号(事件驱动) */
static osSemaphoreId_t s_gate[PM_T_N] = {0};        /* 每任务静默门 */

static int s_lock_cnt = 0;                          /* work_lock 计数(idempotent) */
static const char *s_boot_reason = "unknown";       /* 开机原因(loc_pm_start 缓存) */
static volatile uint32_t s_next_wake = 0;           /* 下次"从休眠唤醒"的 UTC 秒(0=P0/无)，供遥测上报供云端倒计时 */
static volatile uint32_t s_lpm_cnt   = 0;           /* 模组硬件进入低功耗(+MLPMENTER URC)累计次数，作为"真休眠"佐证 */

/****************************************************************************
 * work_lock 计数封装（全模块唯一 cm_pm_work_* 调用点）
 ****************************************************************************/
static void pm_lock(void)
{
    if (s_lock_cnt == 0) cm_pm_work_lock();
    s_lock_cnt++;
}
/* 强制释放到未持锁(进入休眠前调用，抵消 P0 期间的常驻锁) */
static void pm_unlock_all(void)
{
    if (s_lock_cnt > 0) { s_lock_cnt = 0; cm_pm_work_unlock(); }
}

/****************************************************************************
 * 秒 → cm_tm_t（本地实现，不依赖 newlib-nano 的 time.h；改自 examples/alarm）
 ****************************************************************************/
#define PM_SEC_PER_DAY   86400UL
static const int PM_MDAYS[12] = { 31,28,31,30,31,30,31,31,30,31,30,31 };

static int pm_is_leap(int y) { return (((y % 4 == 0) && (y % 100 != 0)) || (y % 400 == 0)); }

static void pm_sec_to_tm(uint64_t sec, cm_tm_t *t)
{
    unsigned long lday = (unsigned long)(sec / PM_SEC_PER_DAY);
    unsigned long lsec = (unsigned long)(sec % PM_SEC_PER_DAY);
    int y = 1970;
    for (;;)
    {
        int dpy = pm_is_leap(y) ? 366 : 365;
        if (lday >= (unsigned long)dpy) { lday -= dpy; y++; } else break;
    }
    t->tm_year = y;
    int mon = 0;
    for (; mon < 12; mon++)
    {
        int dim = (mon == 1 && pm_is_leap(y)) ? 29 : PM_MDAYS[mon];
        if (lday >= (unsigned long)dim) lday -= dim; else break;
    }
    t->tm_mon  = mon + 1;
    t->tm_mday = (int)lday + 1;
    t->tm_hour = (int)((lsec / 3600) % 24);
    t->tm_min  = (int)((lsec % 3600) / 60);
    t->tm_sec  = (int)((lsec % 3600) % 60);
}

/* 在 now+after_s 处设 RTC 闹钟，并记录触发类型。after_s 至少 5s。 */
static void pm_arm_rtc(uint32_t after_s, rtc_kind_e kind)
{
    if (after_s < 5) after_s = 5;
    uint64_t now_utc = cm_rtc_get_current_time();
    uint64_t base = now_utc + (uint64_t)cm_rtc_get_timezone() * 3600;
    cm_tm_t at;
    pm_sec_to_tm(base + after_s, &at);
    s_rtc_kind = kind;
    /* 记录"从休眠唤醒"的绝对 UTC 时刻(供遥测 nwk 上报)：只有结束一段休眠的闹钟才算
       (REPORT=占空比到点上报, WIN_END=时段结束回P0)；WIN_START/HOLD_END 不是从休眠唤醒。 */
    s_next_wake = (kind == RTC_REPORT || kind == RTC_WIN_END) ? (uint32_t)(now_utc + after_s) : 0;
    if (cm_rtc_set_alarm(&at) == 0)
        cm_rtc_enable_alarm(true);
    else
        loc_dbg_printf("[PM] set_alarm fail (kind=%d)", (int)kind);
}

/* 当前 UTC 分钟/日 [0,1439) */
static int pm_minute_of_day(void)
{
    uint64_t sec = cm_rtc_get_current_time();
    return (int)((sec % PM_SEC_PER_DAY) / 60);
}

/* 分钟位于休眠时段 [w0,w1) 内？支持跨零点(w0>w1，如 23:00-06:00) */
static int pm_in_window(int mod, int w0, int w1)
{
    if (w0 == w1) return 0;                 /* 空时段 */
    if (w0 < w1)  return (mod >= w0 && mod < w1);
    return (mod >= w0 || mod < w1);         /* 跨零点 */
}

/* 到下一个边界(分钟 b)的秒数 */
static uint32_t pm_secs_until_minute(int b)
{
    uint64_t sec = cm_rtc_get_current_time();
    int      mod_sec = (int)(sec % PM_SEC_PER_DAY);
    int      tgt_sec = b * 60;
    int      d = tgt_sec - mod_sec;
    if (d <= 0) d += (int)PM_SEC_PER_DAY;
    return (uint32_t)d;
}

/****************************************************************************
 * 门：各周期任务尾部调用
 ****************************************************************************/
void loc_pm_pace_bg(loc_pm_task_e who, uint32_t sec)
{
    /* who 越界，或 gate 尚未建立(loc_pm_start 之前周期任务已在跑) → 退回普通 osDelay，
       绝不对 NULL 信号量调用 acquire(会立即返回导致忙循环)。 */
    if (who >= PM_T_N || s_gate[who] == NULL) { osDelay(sec ? sec * (1000 / 5) : 1); return; }
    if (s_mode == LOC_PM_P0)
    {
        osDelay(sec ? sec * (1000 / 5) : 1);
        return;
    }
    /* 休眠：park 到 PM 放行(回 P0 时释放全部门) */
    osSemaphoreAcquire(s_gate[who], osWaitForever);
}

void loc_pm_wait_window(loc_pm_task_e who, uint32_t sec)
{
    /* who 越界，或 gate 尚未建立(loc_pm_start 之前周期任务已在跑) → 退回普通 osDelay，
       绝不对 NULL 信号量调用 acquire。 */
    if (who >= PM_T_N || s_gate[who] == NULL) { osDelay(sec ? sec * (1000 / 5) : 1); return; }
    if (s_mode == LOC_PM_P0 || s_window_open)
    {
        osDelay(sec ? sec * (1000 / 5) : 1);   /* 照常采点/上报(唤醒不及时改由服务端修，避免打断启动) */
        return;
    }
    osSemaphoreAcquire(s_gate[who], osWaitForever);
}

/****************************************************************************
 * 外设开关（经各模块导出的钩子；均内部加 AT 锁串行化）
 ****************************************************************************/
static void pm_gnss(int on)          { loc_diag_gnss_power(on); }
static void pm_mqtt_suspend(void)    { loc_mqtt_net_suspend(); }
static void pm_mqtt_resume(void)     { loc_mqtt_net_resume(); }

/****************************************************************************
 * 状态迁移
 ****************************************************************************/
/* 打印一行完整状态快照(供每次休眠/唤醒时诊断"到底为什么")。仅 PM 线程调用(可安全打印)。 */
static void pm_log_state(const char *tag)
{
    loc_dbg_printf("[PM] %s | mode=P%d prof=%d period=%us win=%d-%d lock=%d nwk=%u lpm=%u",
                   tag, (int)s_mode, (int)s_prof, (unsigned int)s_period_s,
                   (int)s_win0, (int)s_win1, s_lock_cnt,
                   (unsigned int)s_next_wake, (unsigned int)s_lpm_cnt);
}

/* 回到 P0：持锁、开 GNSS、(若曾断连)恢复 MQTT、放行全部任务门。 */
static void pm_goto_p0(const char *why)
{
    loc_pm_mode_e prev = s_mode;
    loc_dbg_printf("[PM] WAKE -> P0 (why=%s, from=P%d)", why ? why : "", (int)prev);
    s_window_open = 0;
    s_next_wake = 0;                            /* P0 无"下次唤醒" */
    if (prev == LOC_PM_P2) pm_mqtt_resume();   /* P2 曾断连，先复连 */
    pm_gnss(1);
    s_mode = LOC_PM_P0;
    pm_lock();                                  /* P0 常驻持锁(不睡) */
    for (int i = 0; i < PM_T_N; i++)
        if (s_gate[i]) osSemaphoreRelease(s_gate[i]);   /* 唤醒所有 park 的任务(含打断上报任务定时等待→秒级补报 pm=0) */
    pm_log_state("P0 ready");
}

/* 进入休眠(P1/P2)：关外设、park 任务、解锁允许 LP。RTC 唤醒由调用方另行 arm。 */
static void pm_enter_sleep(loc_pm_mode_e mode)
{
    loc_dbg_printf("[PM] SLEEP -> P%d (prof=%d period=%us win=%d-%d)",
                   (int)mode, (int)s_prof, (unsigned int)s_period_s, (int)s_win0, (int)s_win1);
    s_window_open = 0;
    s_mode = mode;                              /* 各任务下次进门即 park */
    osDelay(1200 / 5);                          /* 给 mqtt(1s tick)等任务时间到门口 park */
    pm_gnss(0);                                 /* 关 GNSS 省电 */
    if (mode == LOC_PM_P2) pm_mqtt_suspend();   /* 断 MQTT 灭 keepalive */
    pm_unlock_all();                            /* 释放常驻锁 → 允许深睡 */
    pm_log_state("sleeping");                   /* 此后应见 +MLPMENTER 使 lpm 递增(拔 USB 才会真睡) */
}

/* 强制汇报采集窗口：唤醒后做一次"多源定位"——基站(cell) + WiFi + GPS，
   拿到 GPS fix 且已过下限即提前收工(省电)；否则最多等 PM_ACQUIRE_S(定位超时)，
   带着已拿到的结果(基站/WiFi)回睡。s_mode 保持 P1/P2 不变。 */
static void pm_report_window(void)
{
    loc_pm_mode_e mode = s_mode;
    loc_dbg_printf("[PM] REPORT window open (P%d, period=%us, min=%us, max=%us)",
                   (int)mode, (unsigned int)s_period_s, PM_ACQUIRE_MIN_S, PM_ACQUIRE_S);
    pm_lock();                                  /* 窗口内保持唤醒 */
    /* 无论 P1/P2 都确保 MQTT 已连：深睡期间 keepalive 得不到服务、TCP 连接会被网络/broker
       断开(P1 也会掉线)，而重连逻辑(mqtt 任务)在休眠时被 park。故每个汇报窗口都主动
       复连一次(已连则 loc_mqtt_net_resume 内部直接返回)，避免设备掉线后再也上不来。 */
    pm_mqtt_resume();
    pm_gnss(1);
    osDelay(PM_FIX_SETTLE_S * (1000 / 5));

    s_window_open = 1;                          /* 放行 mqtt(GPS location)/stat(遥测) 任务 */
    if (s_gate[PM_T_MQTT]) osSemaphoreRelease(s_gate[PM_T_MQTT]);
    if (s_gate[PM_T_STAT]) osSemaphoreRelease(s_gate[PM_T_STAT]);

    /* 基站定位：立即同步上报(已注册即有，最可靠)。WiFi：异步 worker 扫描，扫完自行上报。 */
    loc_locaux_report_cells(NULL);
    loc_locaux_request_wifi(NULL);

    /* 采集窗口上限=min(定位超时, 汇报周期)；短周期时窗口不超过周期本身。 */
    uint32_t cap = PM_ACQUIRE_S;
    uint32_t period = s_period_s ? s_period_s : PM_DUTY_DEFAULT_S;
    if (cap > period) cap = period;
    for (uint32_t i = 0; i < cap; i++)
    {
        osDelay(1000 / 5);                      /* 1s；期间 mqtt 每秒采 GPS，有 fix 即发 location */
        if (i + 1 >= PM_ACQUIRE_MIN_S && loc_gnss_fix() >= 2)
        {
            loc_dbg_printf("[PM] GPS fixed @%us, close early", (unsigned int)(i + 1));
            break;                              /* 拿到 GPS fix 且已给基站/WiFi 足够时间 → 提前回睡 */
        }
    }

    int fix = loc_gnss_fix();                   /* 记录本窗口最终 GPS 定位模式(2/3=有效) */
    s_window_open = 0;                          /* 关窗：任务下次进门重新 park */
    osDelay(1200 / 5);                          /* 等 mqtt/stat 回到门口 park */
    pm_gnss(0);
    if (mode == LOC_PM_P2) pm_mqtt_suspend();
    pm_unlock_all();
    loc_dbg_printf("[PM] REPORT window closed (gps_fix=%d, next_wake=%u, lpm=%u)",
                   fix, (unsigned int)s_next_wake, (unsigned int)s_lpm_cnt);
}

/* 按当前 profile 安排下一次 RTC；进入相应休息态。调用前应已处于 P0。 */
static void pm_apply_profile(void)
{
    switch (s_prof)
    {
    case LOC_PM_PROF_DUTY:
    {
        uint32_t p = s_period_s ? s_period_s : PM_DUTY_DEFAULT_S;
        if (p < PM_DUTY_MIN_S) p = PM_DUTY_MIN_S;
        pm_enter_sleep(LOC_PM_P1);
        pm_arm_rtc(p, RTC_REPORT);   /* s_next_wake=now+p，先排下次 */
        pm_report_window();          /* 立即做一次首报(多源定位+pm=1遥测)，让云端尽快知道已休眠 */
        break;
    }
    case LOC_PM_PROF_WINDOW:
    {
        int mod = pm_minute_of_day();
        if (pm_in_window(mod, s_win0, s_win1))
        {
            pm_enter_sleep(LOC_PM_P1);
            pm_arm_rtc(pm_secs_until_minute(s_win1), RTC_WIN_END);
        }
        else
        {
            /* 时段外：保持 P0，到时段起再睡 */
            pm_arm_rtc(pm_secs_until_minute(s_win0), RTC_WIN_START);
        }
        break;
    }
    case LOC_PM_PROF_ALWAYS:
    default:
        /* 常驻 P0，不设闹钟 */
        break;
    }
}

/****************************************************************************
 * 请求处理
 ****************************************************************************/
static void pm_take_request(req_kind_e *kind, loc_pm_mode_e *mode, uint32_t *period,
                            loc_pm_profile_e *prof, uint32_t *w0, uint32_t *w1, uint32_t *pp)
{
    if (s_mtx) osMutexAcquire(s_mtx, osWaitForever);
    *kind = s_req_kind; s_req_kind = REQ_NONE;
    *mode = s_req_mode; *period = s_req_period;
    *prof = s_req_prof; *w0 = s_req_win0; *w1 = s_req_win1; *pp = s_req_pperiod;
    if (s_mtx) osMutexRelease(s_mtx);
}

/****************************************************************************
 * PM 主线程
 ****************************************************************************/
static void loc_pm_task(void *arg)
{
    (void)arg;

    /* 开机为 P0 持锁。若持久 profile 非常连，则先停留 PM_BOOT_GRACE_S 秒(等连网+首次定位
       上报)再进入休息态，避免一开机就睡过首报。 */
    s_mode = LOC_PM_P0;
    pm_lock();
    if (s_prof != LOC_PM_PROF_ALWAYS)
        pm_arm_rtc(PM_BOOT_GRACE_S, RTC_HOLD_END);

    for (;;)
    {
        osSemaphoreAcquire(s_wake, osWaitForever);   /* 等任意事件 */

        /* 每次唤醒只处理一类事件(优先级 请求 > 手动 > RTC)。若多事件被二值信号量合并
           或处理期间又到新事件，末尾的兜底 release 保证下一轮继续处理，不丢事件。 */

        /* 1) 处理显式请求(优先级最高)：重设调度，作废挂起的旧 RTC */
        if (s_req_kind != REQ_NONE)
        {
            req_kind_e k; loc_pm_mode_e m; uint32_t per;
            loc_pm_profile_e pr; uint32_t w0, w1, pp;
            pm_take_request(&k, &m, &per, &pr, &w0, &w1, &pp);
            s_ev_rtc = 0; s_rtc_kind = RTC_NONE;

            if (k == REQ_SLEEP)
            {
                if (m == LOC_PM_P3)
                {
                    loc_dbg_printf("[PM] poweroff (P3)");
                    osDelay(300 / 5);
                    cm_pm_poweroff();
                    /* 不返回 */
                }
                else if (m == LOC_PM_P1 || m == LOC_PM_P2)
                {
                    pm_enter_sleep(m);
                    uint32_t p = per ? per : (s_period_s ? s_period_s : PM_DUTY_DEFAULT_S);
                    if (p < PM_DUTY_MIN_S) p = PM_DUTY_MIN_S;
                    pm_arm_rtc(p, RTC_REPORT);   /* s_next_wake=now+p */
                    pm_report_window();          /* 立即首报(多源定位+pm=1)，云端~1min即知已休眠 */
                }
            }
            else if (k == REQ_PROFILE)
            {
                s_prof = pr; s_period_s = pp; s_win0 = (uint16_t)w0; s_win1 = (uint16_t)w1;
                if (s_mode != LOC_PM_P0) pm_goto_p0("profile change");
                pm_apply_profile();
            }
        }
        /* 2) 手动唤醒(短信/来电/电源键/wake 命令/MQTT 下行)：超越挂起的旧 RTC */
        else if (s_ev_wake)
        {
            s_ev_wake = 0;
            s_ev_rtc = 0; s_rtc_kind = RTC_NONE;
            if (s_mode != LOC_PM_P0) pm_goto_p0(s_wake_why);
            else loc_dbg_printf("[PM] wake (why=%s) already P0, hold refresh", s_wake_why);
            pm_arm_rtc(PM_WAKE_HOLD_S, RTC_HOLD_END);
        }
        /* 3) RTC 闹钟到点 */
        else if (s_ev_rtc)
        {
            s_ev_rtc = 0;
            rtc_kind_e kind = s_rtc_kind;
            s_rtc_kind = RTC_NONE;
            switch (kind)
            {
            case RTC_REPORT:                       /* 占空比：上报一次再回睡 */
                if (s_mode == LOC_PM_P1 || s_mode == LOC_PM_P2)
                {
                    uint32_t p = s_period_s ? s_period_s : PM_DUTY_DEFAULT_S;
                    if (p < PM_DUTY_MIN_S) p = PM_DUTY_MIN_S;
                    pm_arm_rtc(p, RTC_REPORT);     /* 先排下次(s_next_wake=now+p)，再上报，使遥测 nwk 指向下次唤醒 */
                    pm_report_window();
                }
                break;
            case RTC_WIN_START:                    /* 时段到：进入休眠 */
                pm_enter_sleep(LOC_PM_P1);
                pm_arm_rtc(pm_secs_until_minute(s_win1), RTC_WIN_END);
                break;
            case RTC_WIN_END:                      /* 时段结束：回 P0，安排下个时段 */
                pm_goto_p0("window end");
                pm_arm_rtc(pm_secs_until_minute(s_win0), RTC_WIN_START);
                break;
            case RTC_HOLD_END:                     /* 手动保持到期：回休息策略 */
                if (s_mode == LOC_PM_P0) pm_apply_profile();
                break;
            default:
                break;
            }
        }

        /* 兜底：若仍有挂起事件(被二值信号量合并 / 处理期间新到)，再触发一轮，防丢事件 */
        if (s_req_kind != REQ_NONE || s_ev_wake || s_ev_rtc)
            osSemaphoreRelease(s_wake);
    }
}

/****************************************************************************
 * 唤醒源回调（回调上下文：只置标志 + 释放信号量，禁阻塞/打印）
 ****************************************************************************/
static void pm_rtc_cb(void)
{
    s_ev_rtc = 1;
    if (s_wake) osSemaphoreRelease(s_wake);
}

/* 短信到达(+CMTI:)唤醒 */
static void pm_sms_cb(uint8_t *urc, int32_t urc_len)
{
    (void)urc; (void)urc_len;
    s_wake_why = "sms";
    s_ev_wake = 1;
    if (s_wake) osSemaphoreRelease(s_wake);
}

/* 来电振铃(RING)唤醒 */
static void pm_ring_cb(uint8_t *urc, int32_t urc_len)
{
    (void)urc; (void)urc_len;
    s_wake_why = "call";
    s_ev_wake = 1;
    if (s_wake) osSemaphoreRelease(s_wake);
}

/* 睡眠指示 URC：+MLPMENTER 表示模组真的进入了硬件低功耗。仅计数(不阻塞)，作为"真休眠"佐证；
   不释放 s_wake(这不是唤醒事件，是进睡事件)。 */
static void pm_lpm_urc_cb(uint8_t *urc, int32_t urc_len)
{
    (void)urc; (void)urc_len;
    s_lpm_cnt++;
}

#if PM_POWERKEY_WAKE_EN
static void pm_powerkey_cb(cm_powerkey_event_e event)
{
    if (event == CM_POWERKEY_EVENT_PRESS)
    {
        s_wake_why = "powerkey";
        s_ev_wake = 1;
        if (s_wake) osSemaphoreRelease(s_wake);
    }
}
#endif

/* cm_pm_init 进/出低功耗回调：休眠期被反复触发，不能放业务，仅留空(可加计数)。 */
static void pm_enter_cb(void) { }
static void pm_exit_cb(uint32_t reason) { (void)reason; }

/****************************************************************************
 * 公共 API
 ****************************************************************************/
loc_pm_mode_e loc_pm_get_mode(void) { return s_mode; }

const char *loc_pm_boot_reason(void) { return s_boot_reason; }

uint32_t loc_pm_next_wake(void)
{
    return (s_mode == LOC_PM_P1 || s_mode == LOC_PM_P2) ? s_next_wake : 0;
}

uint32_t loc_pm_lpm_count(void) { return s_lpm_cnt; }

int loc_pm_is_awake(void) { return (s_mode == LOC_PM_P0 || s_window_open) ? 1 : 0; }

int loc_pm_request_sleep(loc_pm_mode_e mode, uint32_t period_s)
{
    if (mode != LOC_PM_P1 && mode != LOC_PM_P2 && mode != LOC_PM_P3) return -1;
    if (s_mtx) osMutexAcquire(s_mtx, osWaitForever);
    s_req_kind = REQ_SLEEP; s_req_mode = mode; s_req_period = period_s;
    if (s_mtx) osMutexRelease(s_mtx);
    if (s_wake) osSemaphoreRelease(s_wake);
    return 0;
}

/* 回调安全(不加锁)：短信/来电 URC、电源键、MQTT 下行、cmd "wake" 均可调。 */
void loc_pm_wake(const char *why)
{
    s_wake_why = (why && why[0]) ? why : "cmd";
    s_ev_wake = 1;
    if (s_wake) osSemaphoreRelease(s_wake);
}

void loc_pm_set_profile(loc_pm_profile_e prof, uint32_t period_s, uint16_t win0, uint16_t win1)
{
    if (s_mtx) osMutexAcquire(s_mtx, osWaitForever);
    s_req_kind = REQ_PROFILE; s_req_prof = prof;
    s_req_pperiod = period_s; s_req_win0 = win0; s_req_win1 = win1;
    if (s_mtx) osMutexRelease(s_mtx);
    if (s_wake) osSemaphoreRelease(s_wake);
}

void loc_pm_start(void)
{
    if (s_mtx == NULL)  s_mtx  = osMutexNew(NULL);
    if (s_wake == NULL) s_wake = osSemaphoreNew(1, 0, NULL);
    for (int i = 0; i < PM_T_N; i++)
        if (s_gate[i] == NULL) s_gate[i] = osSemaphoreNew(1, 0, NULL);

    /* 缓存开机原因(区分正常/RTC 唤醒/看门狗，供遥测上报，落地 FIRMWARE_TODO#4) */
    switch (cm_pm_get_power_on_reason())
    {
    case CM_PM_POWER_ON:      s_boot_reason = "power";   break;
    case CM_PM_RTC_ALARM:     s_boot_reason = "rtc";     break;
    case CM_PM_ERROR_RESET:   s_boot_reason = "wdt";     break;
    case CM_PM_RD_PRO_MODE:   s_boot_reason = "rd";      break;
    case CM_PM_CHARG_POW_OFF: s_boot_reason = "charge";  break;
    default:                  s_boot_reason = "unknown"; break;
    }
    loc_dbg_printf("[PM] boot reason: %s", s_boot_reason);

    /* 从持久配置恢复省电策略(重启/断电后沿用) */
    s_prof     = (loc_pm_profile_e)loc_cfg_get_pm_profile();
    s_period_s = loc_cfg_get_wake_period();
    s_win0     = loc_cfg_get_win_start();
    s_win1     = loc_cfg_get_win_end();

    /* 注册唤醒源 */
    cm_rtc_register_alarm_cb(pm_rtc_cb);
    cm_virt_at_urc_cb_reg((const uint8_t *)"+CMTI:", pm_sms_cb);   /* 短信到达 */
    cm_virt_at_urc_cb_reg((const uint8_t *)"RING",   pm_ring_cb);  /* 来电振铃 */

    /* 启用模组"睡眠指示"URC 并捕获 +MLPMENTER：作为设备真正进入硬件低功耗的被动佐证
       (AT+MLPMCFG="sleepind",2 实测经虚拟通道可用；ML307C 支持 sleepind)。上报 lpm 计数，
       每个汇报周期若 lpm 递增即证明"真的睡着了"；不增说明有东西挡着(如插着USB/任务没退出)。 */
    {
        char rsp[64];
        loc_at_exec("AT+MLPMCFG=\"sleepind\",2", rsp, sizeof(rsp), 3);
    }
    cm_virt_at_urc_cb_reg((const uint8_t *)"+MLPMENTER", pm_lpm_urc_cb);
#if PM_POWERKEY_WAKE_EN
    cm_pm_powerkey_regist_callback(pm_powerkey_cb);                /* 电源键唤醒(注册后长按不再自动关机) */
#endif

    cm_pm_cfg_t cfg = { pm_enter_cb, pm_exit_cb };
    cm_pm_init(cfg);

    osThreadAttr_t attr = {0};
    attr.name       = "pm";
    attr.stack_size = 4 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_pm_task, NULL, &attr);
}
