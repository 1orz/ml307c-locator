/**
 * @file    loc_diag.h
 * @brief   串口诊断输出 + GNSS/NMEA
 *
 * 负责打开 GNSS（与定位上报共用），并周期性通过 cm_log_printf（调试口）
 * 输出：联网状态 / 电量 / 信号强度 / ICCID / SN / IMEI / GNSS 状态 / NMEA。
 * 同时根据信号强度、定位状态更新 LED 指示。
 */
#ifndef __LOC_DIAG_H__
#define __LOC_DIAG_H__

#include "cm_gnss.h"   /* cm_gnss_location_info_t (loc_diag_fix_mode) */

void loc_diag_start(void);   /* 打开 GNSS + 注册 NMEA 回调 + 启动周期诊断任务 */

/* 【GSA统一】有效定位模式(NMEA GSA 权威快照优先)：0=无定位 2=2D 3=3D。
   GSA 快照过期/尚无数据时回落 cm_gnss_get_location_info 的平台 struct 判定
   (ML307A: GGA fix>=1 有效+星数推断；ML307C: GSA fix 直用)。gi/got 为调用方已
   取得的定位结构(避免重复持锁查询)；used_out 可 NULL，写入参与解算卫星数
   (GSA 各星座行加总，比 struct nsat 准)。 */
int loc_diag_fix_mode(const cm_gnss_location_info_t *gi, int got, int *used_out);

/* 组装 GPS 诊断 JSON(各星座可见数v/有信号数t/最强信噪比snr + fix/used/hdop)。
   返回写入字节数(<=0 失败)。供 gpsdiag 下行命令调用。 */
int  loc_diag_build_diag(char *buf, int sz);

/* 供 loc_pm 在休眠/唤醒窗口开关 GNSS 省电：on=1 打开(等价 diag 内部初始化)，
   on=0 关闭(cm_gnss_close)。内部串行化(AT 锁)，并同步 diag 的已开标志避免自动重开冲突。 */
void loc_diag_gnss_power(int on);

#endif /* __LOC_DIAG_H__ */
