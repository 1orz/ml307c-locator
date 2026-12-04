/**
 * @file    loc_pm.h
 * @brief   省电模式(P0-P3)状态机 + 多源唤醒 + 周期任务协作式静默门
 *
 * 档位：
 *   P0 追踪   —— GNSS 1Hz + MQTT 常连 + 全速轮询，持 work_lock 永不深睡（现状/默认）。
 *   P1 在线待机 —— MQTT 保持连接、GNSS 与周期任务静默、解锁 work_lock 允许 DRX 深睡；
 *                 RTC 定时/MQTT 下行/短信/来电/电源键均可唤醒。
 *   P2 长待机   —— 同 P1 但主动断开 MQTT（灭 keepalive），最省电；仅 RTC/短信/来电/电源键唤醒。
 *   P3 关机     —— cm_pm_poweroff()，仅电源键可再开机（RTC 不能关机态开机）。
 *
 * 静止策略(profile，持久配置)决定"休息态"：
 *   ALWAYS —— 常驻 P0。
 *   DUTY   —— 常驻 P1，每 wake_period_s 秒自动醒来上报一次再回睡（占空比）。
 *   WINDOW —— 常驻 P0，但每天 [win0,win1) 分钟时段休眠(P1)，时段结束自动醒来。
 *
 * 任何唤醒事件(RTC 上报窗口/短信/来电/电源键/wake 命令)都会打开一个"活动窗口"，
 * 窗口内等价 P0；窗口到期无新事件则回到 profile 休息态。
 *
 * 线程模型：所有唤醒源(RTC/URC/powerkey)回调只投信号量，业务全在 PM 线程做
 * （回调内禁阻塞/打印，符合 SDK 约束）。各周期任务用 loc_pm_pace_*() 替换尾部 osDelay，
 * 休眠期被 park，实现"全部任务退出运行态"从而模组自动进 LP。
 */
#ifndef __LOC_PM_H__
#define __LOC_PM_H__

#include <stdint.h>

/* 省电档位 */
typedef enum {
    LOC_PM_P0 = 0,   /* 追踪(常速)      */
    LOC_PM_P1 = 1,   /* 在线待机(保连)   */
    LOC_PM_P2 = 2,   /* 长待机(断连)     */
    LOC_PM_P3 = 3,   /* 关机            */
} loc_pm_mode_e;

/* 静止策略(持久 profile) */
typedef enum {
    LOC_PM_PROF_ALWAYS = 0,  /* 常驻 P0            */
    LOC_PM_PROF_DUTY   = 1,   /* 占空比：P1 睡，周期醒来上报 */
    LOC_PM_PROF_WINDOW = 2,   /* 时段：[win0,win1) 睡 P1     */
} loc_pm_profile_e;

/* 周期任务标识（协作式静默门用，每任务一把信号量） */
typedef enum {
    PM_T_MQTT = 0,   /* loc_mqtt 主循环(上报) */
    PM_T_STAT,       /* loc_status 遥测(上报) */
    PM_T_DIAG,       /* loc_diag 诊断(后台)   */
    PM_T_NET,        /* loc_net 网络监测(后台) */
    PM_T_NTP,        /* loc_ntp 校时(后台)    */
    PM_T_AGNSS,      /* loc_agnss(后台)       */
    PM_T_LED,        /* loc_led(后台)         */
    PM_T_N
} loc_pm_task_e;

/* 启动 PM：创建门信号量与 PM 线程、注册 RTC/短信/来电/电源键唤醒源、cm_pm_init。
   必须在其它周期任务(mqtt/status/diag/net/ntp/agnss/led)启动之后调用。 */
void loc_pm_start(void);

/* 当前档位 */
loc_pm_mode_e loc_pm_get_mode(void);

/* 开机原因字符串(loc_pm_start 时读 cm_pm_get_power_on_reason 缓存)：
   "power"正常/"rtc"闹钟唤醒/"wdt"看门狗/"rd"产线/"charge"/"unknown"。供遥测上报。 */
const char *loc_pm_boot_reason(void);

/* 下次"从休眠唤醒"的 UTC 秒(占空比到点上报/时段结束)；P0 或无排程时返回 0。供遥测 nwk 上报，云端做倒计时。 */
uint32_t loc_pm_next_wake(void);

/* 模组硬件进入低功耗(+MLPMENTER)累计次数：作为"真休眠"被动佐证。每个汇报周期递增即证明真的睡着了。 */
uint32_t loc_pm_lpm_count(void);

/* 是否处于"清醒态"(P0 或活动窗口内)：供 LED 任务顶部判断是否点灯 */
int loc_pm_is_awake(void);

/* 一次性进入休眠(cmd 通道 "sleep" 命令)：mode 取 P1/P2/P3；period_s 为该次自动回睡的
   RTC 唤醒周期(仅 P1/P2，0=用当前 profile 周期或默认)。立即生效，覆盖 profile 直到下次唤醒。 */
int loc_pm_request_sleep(loc_pm_mode_e mode, uint32_t period_s);

/* 强制唤醒到 P0 并打开活动窗口(cmd 通道 "wake"、短信/来电/电源键内部亦调用)。 */
void loc_pm_wake(const char *why);

/* 设置持久静止策略(config 通道)：由 loc_cfg 解析后调用。prof/period_s/win0/win1 语义见枚举。
   立即按新策略重新调度(如从 ALWAYS 改 DUTY 会开始占空比休眠)。 */
void loc_pm_set_profile(loc_pm_profile_e prof, uint32_t period_s, uint16_t win0, uint16_t win1);

/* ---- 协作式静默门：替换各周期任务尾部 osDelay ---- */
/* 后台任务(diag/net/ntp/agnss/led)：P0 等价 osDelay(sec)；休眠期 park 到回 P0。 */
void loc_pm_pace_bg(loc_pm_task_e who, uint32_t sec);
/* 上报任务(mqtt/stat)：P0 或活动窗口内等价 osDelay(sec)（照常采点/上报）；
   休眠且窗口关闭时 park 到下个唤醒窗口或回 P0。 */
void loc_pm_wait_window(loc_pm_task_e who, uint32_t sec);

#endif /* __LOC_PM_H__ */
