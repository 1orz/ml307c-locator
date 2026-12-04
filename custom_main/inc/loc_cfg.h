/**
 * @file    loc_cfg.h
 * @brief   运行配置（上报间隔等）+ flash 持久化
 *
 * 配置项可被下行 MQTT 命令远程修改（见 loc_mqtt.c），修改后立即写入
 * 文件系统（cm_fs），重启沿用。开机调用 loc_cfg_load() 加载，读不到/损坏则用默认值。
 */
#ifndef __LOC_CFG_H__
#define __LOC_CFG_H__

#include <stdint.h>

/* 取值范围与默认值 */
#define LOC_CFG_INT_MIN          1      /* 定位上报间隔下限(s) */
#define LOC_CFG_INT_MAX          1800   /* 定位上报间隔上限(s) */
#define LOC_CFG_INT_DEFAULT      10

#define LOC_CFG_STATUS_MIN       5      /* 状态上报间隔下限(s) */
#define LOC_CFG_STATUS_MAX       3600   /* 状态上报间隔上限(s) */
#define LOC_CFG_STATUS_DEFAULT   60

/* AGNSS 辅助数据缓存复用时长(分钟)。0=关闭AGNSS(不下载,不耗流量)；
   >0=该时长内复用模组已有星历不重新下载。受限于辅助数据有效期 120min。 */
#define LOC_CFG_AGNSS_MIN        0      /* 0 表示关闭 */
#define LOC_CFG_AGNSS_MAX        120    /* 辅助数据有效期上限 */
#define LOC_CFG_AGNSS_DEFAULT    90

/* 省电静止策略：0=常连(P0) 1=占空比休眠(P1周期唤醒) 2=时段休眠(P1) —— 见 loc_pm.h */
#define LOC_CFG_PM_MIN           0
#define LOC_CFG_PM_MAX           2
#define LOC_CFG_PM_DEFAULT       0      /* 默认常连，行为同改造前 */

/* 强制汇报周期(s)：休眠多久自动醒来做一次多源(基站/WiFi/GPS)定位上报。
   范围 3min ~ 7天(故 wake_period_s 用 uint32)；默认 30min。 */
#define LOC_CFG_WAKE_MIN         180        /* 3 min  */
#define LOC_CFG_WAKE_MAX         604800     /* 7 day  */
#define LOC_CFG_WAKE_DEFAULT     1800       /* 30 min */

/* 时段休眠起止(分钟/日, [0,1439], UTC)。起==止 视为未启用时段 */
#define LOC_CFG_WIN_MIN          0
#define LOC_CFG_WIN_MAX          1439
#define LOC_CFG_WIN_DEFAULT      0

/* 串口日志总开关：1=输出 0=静默。默认开启(同改造前行为)，可被服务端远程改并持久化。 */
#define LOC_CFG_LOG_DEFAULT      1

/* 加载配置（开机调用一次）。无文件/校验失败时写入默认值。 */
void loc_cfg_load(void);

/* 读取当前值 */
uint16_t loc_cfg_get_loc_interval(void);     /* 定位上报间隔(s) */
uint16_t loc_cfg_get_status_interval(void);  /* 状态上报间隔(s) */
int      loc_cfg_get_move_trigger(void);     /* 1=开启位移触发省流量 */
uint8_t  loc_cfg_get_agnss_cache(void);      /* AGNSS缓存复用时长(分钟)，0=关闭 */
uint32_t loc_cfg_get_applied_ts(void);       /* 已应用的 desired 单调序号(防回放) */
uint8_t  loc_cfg_get_pm_profile(void);       /* 省电策略 0/1/2 */
uint32_t loc_cfg_get_wake_period(void);      /* 强制汇报周期(s)，3min~7天 */
uint16_t loc_cfg_get_win_start(void);        /* 时段休眠起(分钟/日) */
uint16_t loc_cfg_get_win_end(void);          /* 时段休眠止(分钟/日) */
uint8_t  loc_cfg_get_log_en(void);           /* 串口日志总开关 1=输出 0=静默 */

/* 整包应用远程期望配置（desired）：对全部字段做范围校验，任一非法则整包拒绝、
   不做部分写；全部合法时一次性赋值并设 applied_ts，单次落盘。
   返回 0 成功，<0 字段越界（配置保持不变）。 */
int loc_cfg_apply_desired(long loc_sec, long status_sec, int move_on, long agnss_min,
                          long pm_profile, long wake_period, long win0, long win1,
                          long log_on, uint32_t ts);

#endif /* __LOC_CFG_H__ */
