/**
 * @file    loc_ntp.h
 * @brief   NTP 网络校时（多服务器互备，周期强制同步）
 *
 * 校准 RTC，保证各上报的 UTC 时间戳 ts 准确。时区固定为 0(UTC)。
 */
#ifndef __LOC_NTP_H__
#define __LOC_NTP_H__

/* 启动 NTP 校时后台任务 */
void loc_ntp_start(void);

/* 是否已成功校时过一次（1=已校时，供状态上报参考） */
int loc_ntp_time_ok(void);

#endif /* __LOC_NTP_H__ */
