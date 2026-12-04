/**
 * @file    loc_mqtt.h
 * @brief   ML307C-GC 内置GNSS定位 + MQTT周期上报
 * @copyright Copyright (c) 2026 locator authors. SPDX-License-Identifier: MPL-2.0
 */
#ifndef __LOC_MQTT_H__
#define __LOC_MQTT_H__

/* 设备 ID 与各 topic 现按模组 SN 运行时构建，见 loc_id.h */

/**
 * @brief 启动定位上报功能（创建后台任务，立即返回）
 * @return 0-成功 -1-失败
 */
int loc_mqtt_start(void);

/**
 * @brief MQTT 是否已连接
 * @return 1-已连接 0-未连接
 */
int loc_mqtt_is_connected(void);

/**
 * @brief 通过共享 MQTT 连接发布一条消息（QoS1），供 loc_status 等模块复用
 * @param [in] topic   主题
 * @param [in] payload 负载
 * @param [in] len     负载长度
 * @param [in] retain  1=保留消息 0=普通
 * @return 0-已发布 -1-未连接/失败
 */
int loc_mqtt_publish(const char *topic, const char *payload, int len, int retain);

/**
 * @brief 最近一次 GNSS 定位模式：1=无定位 2=2D 3=3D（0=尚未读取）。
 *        供 status 任务上报 gfix，让云端在无定位期间也能及时知道当前状态。
 */
int loc_gnss_fix(void);

/* 供 loc_pm 的 P2(长待机)使用：断开/复连 MQTT 以消灭/恢复 keepalive。
 * P1 在线待机不需调用(保持连接)。resume 内部重连并重订阅+发上线。 */
void loc_mqtt_net_suspend(void);
void loc_mqtt_net_resume(void);

#endif /* __LOC_MQTT_H__ */
