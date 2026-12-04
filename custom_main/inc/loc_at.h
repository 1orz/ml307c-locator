/**
 * @file    loc_at.h
 * @brief   modem/AT/GNSS 查询串行化锁
 *
 * 背景：cm_modem_*、cm_virt_at_send_sync、cm_sim_*、cm_gnss_* 这些查询共用模组底层
 * 同一条 AT/驱动通道(cm_modem.h 各接口均注明与虚拟通道相关)，SDK 不保证多任务并发
 * 安全。loc_status / loc_net / loc_diag / loc_mqtt / loc_agnss 多个任务会并发查询，
 * 不串行化会导致响应串扰(已观测到 sim=false、ip 串成 iccid、msisdn 乱码)。
 *
 * 用法：在每个任务“成批查询”的前后 loc_at_lock()/loc_at_unlock()。
 *   - 锁内只做查询，不要 osDelay/不要发 MQTT/不要打日志(避免长时间持锁)；
 *   - 不可重入：同一任务不要在已持锁时再次 lock。
 */
#ifndef __LOC_AT_H__
#define __LOC_AT_H__

void loc_at_init(void);     /* 建锁（在任何 modem/GNSS 查询任务启动前调用一次） */
void loc_at_lock(void);     /* 进入 AT 临界区 */
void loc_at_unlock(void);   /* 退出 AT 临界区 */

/* 执行一条 AT 指令（自动补 \r\n、加锁、cm_virt_at_send_sync）。
 *   at        : AT 指令文本(可不带结尾换行)
 *   rsp/rsp_sz: 响应输出缓冲(函数保证 '\0' 结尾)
 *   timeout_s : 超时秒(SDK 同步接口不建议 >5s 的指令)
 * 返回：>=0 响应字节数；<0 失败。 */
int  loc_at_exec(const char *at, char *rsp, int rsp_sz, int timeout_s);

/* 读取 SIM ICCID（AT+MCCID -> +MCCID:8986...，见扩展AT手册 4.6）。
 * 不可用 SDK 的 cm_sim_get_iccid：它发 AT*ICCID? 并按带引号格式 sscanf 提取，
 * 本模组响应无引号，导致"成功"返回空串（loc_status/loc_diag 均改走本接口）。
 * 必须在 loc_at_lock 持锁区内调用（内部复用锁保护的静态响应缓冲，自身不加锁）。
 *   out/outsz : 输出缓冲，须 >=21（19-20 位卡号 + '\0'）
 * 返回：0 成功；-1 失败（out 置空）。调用方自行做格式校验。 */
int  loc_at_read_iccid(char *out, int outsz);

#endif /* __LOC_AT_H__ */
