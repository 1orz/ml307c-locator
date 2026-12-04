/**
 * @file    loc_status.h
 * @brief   设备硬件状态周期上报（电量/信号/网络信息 -> dev/<id>/status）
 *
 * 复用 loc_diag 中已验证的采集调用，组装 JSON 通过 loc_mqtt_publish 发布。
 * 上报间隔取 loc_cfg_get_status_interval()，可远程修改。
 */
#ifndef __LOC_STATUS_H__
#define __LOC_STATUS_H__

/* 启动状态上报后台任务 */
void loc_status_start(void);

#endif /* __LOC_STATUS_H__ */
