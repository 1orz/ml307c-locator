/**
 * @file    loc_agnss.h
 * @brief   AGNSS 辅助定位：联网下载星历数据，加速首次定位(TTFF)
 *
 * 背景：cm_gnss_open(.., CM_AGNSS_ENABLE) 仅"开启 AGNSS 模式"，真正加速首次
 * 定位还必须联网把辅助数据(星历)下载到模组（cm_gnss.h 注释明确要求先调
 * cm_agnss_data_start_update）。辅助数据有效期 120 分钟，需周期性刷新。
 *
 * 本模块负责：等网络就绪 -> (可选)注入参考坐标 -> 下载辅助数据 ->
 *             每 LOC_AGNSS_REFRESH_MIN 分钟刷新；失败按 LOC_AGNSS_RETRY_S 重试。
 *
 * 依赖：GNSS 须已 open(由 loc_diag 完成)且网络(PDP)已激活(由 loc_net 维护)。
 */
#ifndef __LOC_AGNSS_H__
#define __LOC_AGNSS_H__

#include <stdint.h>   /* uint32_t (loc_agnss_state) */

/* 启动 AGNSS 辅助数据维护任务（非阻塞，立即返回） */
void loc_agnss_start(void);

/* 当前模组辅助数据(星历)是否有效。1=有效(定位可借助星历加速) 0=无效/关闭。
   由维护任务周期性更新的缓存值，调用方无额外 SDK 开销、无并发风险。 */
int loc_agnss_data_valid(void);

/* 诊断:实时查询星历状态。*mode: 0=无效 1=有效;*size: 辅助数据大小。返回查询返回码(0=成功)。
   自带 loc_at 锁,勿在持锁区内调用。供 gpsdiag 远程判断"星历到底有没有下下来/是否有效"。 */
int loc_agnss_state(int *mode, uint32_t *size);

/* 注入一个粗略参考坐标(WGS-84，来自服务器 LBS 解析结果)以加速首次定位。
   仅在当前尚未定位(fix<2)时注入，避免用粗坐标覆盖已有真实定位；注入 mode=2
   (ML307C 仅支持，模组定位成功后会自动更新为真实位置)。注入后若仍无定位，热启动
   一次接收机以尽快采用新参考点。线程安全(内部经 loc_at 串行化)。
   返回：1=已注入  0=跳过(已定位/坐标非法/配置失败)。 */
int loc_agnss_inject_refloc(float lat, float lon);

#endif /* __LOC_AGNSS_H__ */
