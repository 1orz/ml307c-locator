/**
 * @file    loc_net.h
 * @brief   网络维护：SIM 就绪 / 注册 / PDP 激活 / 断网重连(升级式恢复)
 *
 * APN：统一走模组默认/核心网签约默认 APN，不做 ICCID 判定、不手动设 APN
 *      （私网卡由核心网 HSS 的 default_apn 兜底）。
 * 断网恢复：常规重驻网失败累计后升级到 CFUN 0→1 重搜网，再失败则重启兜底
 *      （官方 network 示例：模组不会自动重新搜网）。
 */
#ifndef __LOC_NET_H__
#define __LOC_NET_H__

#include <stdbool.h>
#include <stdint.h>

void loc_net_start(void);                     /* 启动网络维护任务（非阻塞） */
bool loc_net_is_ready(void);                  /* PDP 是否已激活（可收发数据） */
bool loc_net_wait_ready(uint32_t timeout_s);  /* 阻塞等待网络就绪，超时返回当前状态 */

/* 维护模式：on=进入(监测环停止查询/重连/不动CFUN，交由调用方接管射频，如 WiFiScan 关射频)，
   off=退出(监测环恢复，自动重新注册/激活)。供 loc_locaux 的 WiFi 扫描使用。 */
void loc_net_set_maintenance(bool on);
bool loc_net_in_maintenance(void);

#endif /* __LOC_NET_H__ */
