/**
 * @file    loc_locaux.h
 * @brief   辅助定位：基站(cell)信息 + WiFi 扫描，原始数据上报供服务器三方解析
 *
 * 两者均“手动触发”(下行命令)，纯 SDK 实现，不用 cm_lbs/不需要平台 key：
 *   - 基站信息：cm_modem_info_cell() 取驻留+邻区(MCC/MNC/TAC/CID/信号)，同步上报；
 *   - WiFi 扫描：cm_wifiscan，放到独立 worker 任务里。默认走【在线共存扫描】(不关射频、
 *     不掉线，LTE 优先在空闲间隙扫，扫完直接上报)；扫描方式由 loc_locaux.c 内的
 *     LOC_WIFI_ONLINE_SCAN 选择(=0 则离线独占：维护模式→CFUN=5→扫描→CFUN=1→等恢复→上报)。
 *     官方约束：切换 CFUN 过程中禁止扫描；非 IDLE 态成功率较低。
 *
 * 结果发布到 dev/ml307c_gc/<SN>/locinfo：
 *   基站: {"src":"cell","ts":..,"req":"..","n":N,"cells":[{"pri":1,"mcc":"460","mnc":"08","tac":..,"cid":..,"pci":..,"rsrp":..,"rssi":..},...]}
 *   WiFi: {"src":"wifi","ts":..,"req":"..","n":N,"aps":[{"mac":"AABBCCDDEEFF","rssi":-52,"ch":6},...]}
 *   "req" 仅在服务器下发命令带请求随机码时出现，原样回带用于请求/响应配对。
 */
#ifndef __LOC_LOCAUX_H__
#define __LOC_LOCAUX_H__

/* 启动 WiFi 扫描 worker 任务（非阻塞）。须在 net/mqtt 之后 */
void loc_locaux_start(void);

/* 同步采集基站(驻留+邻区)信息并发布到 locinfo。返回小区数(>0)/<=0 失败。
   在 MQTT 任务上下文调用(命令处理)，内部加 loc_at 锁，耗时短。
   req: 服务器下发的请求随机码(可为 NULL/空)，原样回带到 locinfo 供请求/响应配对。 */
int  loc_locaux_report_cells(const char *req);

/* 触发一次 WiFi 扫描(异步，交给 worker)。返回 0=已受理 -1=正忙。
   默认在线共存扫描(不断网)；离线模式(LOC_WIFI_ONLINE_SCAN=0)才会 CFUN=5 短暂断网。
   完成后把结果发到 locinfo。req: 请求随机码(可 NULL/空)，回带用于请求/响应配对。 */
int  loc_locaux_request_wifi(const char *req);

#endif /* __LOC_LOCAUX_H__ */
