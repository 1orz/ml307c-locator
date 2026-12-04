/**
 * @file    loc_id.h
 * @brief   设备身份与 MQTT topic（运行时按模组 SN 构建）
 *
 * 设备 ID 取模组 SN(cm_sys_get_sn)，topic 形如：
 *   dev/ml307c_gc/<SN>/location   上行 定位
 *   dev/ml307c_gc/<SN>/status     上行 在线状态(presence，retained，仅 {"online":true/false})
 *   dev/ml307c_gc/<SN>/telemetry  上行 完整硬件遥测(电量/信号/小区/IP...)
 *   dev/ml307c_gc/<SN>/locinfo    上行 辅助定位原始数据(基站cell/WiFi扫描，供服务器三方解析)
 *   dev/ml307c_gc/<SN>/cmd            下行 命令(动作类：reboot/at/cellinfo/wifiscan/gpsdiag)
 *   dev/ml307c_gc/<SN>/cmd/ack        上行 命令回执
 *   dev/ml307c_gc/<SN>/config         下行 期望配置(desired，服务器 retained 下发，整包JSON)
 *   dev/ml307c_gc/<SN>/config/reported 上行 实际生效配置(reported，设备 retained 回报)
 * 这样订阅 dev/ml307c_gc/<SN>/# 即可定位到具体设备；
 * 平台侧也可用 dev/ml307c_gc/+/status 汇聚全部设备。
 *
 * 取不到 SN 时回落为 "unknown"。SN 中非 [A-Za-z0-9_-] 字符会被替换为 '_'
 * （避免 '/'、'+'、'#' 等破坏 MQTT topic 层级）。
 *
 * 用前须先调用 loc_id_init()（在使用 clientid/topic 的模块启动之前）。
 */
#ifndef __LOC_ID_H__
#define __LOC_ID_H__

/* 簇前缀（同型号设备共用），最终 topic = LOC_TOPIC_BASE "/" <SN> "/..." */
#define LOC_TOPIC_BASE   "dev/ml307c_gc"

/* 读取 SN 并构建所有 topic 字符串（幂等，重复调用只构建一次） */
void loc_id_init(void);

/* 设备 ID（= SN，已做 topic 安全化）。供 clientid 与 JSON "dev" 字段使用 */
const char *loc_id_dev(void);

/* 各 topic（指向内部静态缓冲，整个运行期有效，勿修改/释放） */
const char *loc_id_topic_location(void);
const char *loc_id_topic_status(void);     /* presence: {"online":true/false} */
const char *loc_id_topic_telemetry(void);  /* 完整硬件遥测 */
const char *loc_id_topic_locinfo(void);    /* 辅助定位原始数据(cell/wifi) */
const char *loc_id_topic_cmd(void);
const char *loc_id_topic_ack(void);
const char *loc_id_topic_config(void);          /* 下行 期望配置 desired(订阅) */
const char *loc_id_topic_config_reported(void); /* 上行 实际配置 reported(retained) */

#endif /* __LOC_ID_H__ */
