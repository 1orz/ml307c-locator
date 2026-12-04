/**
 * @file    loc_dbg.h
 * @brief   双路调试输出：物理 DEBUG 口(cm_log_printf) + USB 例化串口(cm_usb2com)
 *
 * cm_usb2com_send_data 官方注明"禁止跨多线程使用"，本模块用互斥锁串行化，
 * 因此 loc_net/loc_diag/loc_mqtt 等多个任务可安全调用 loc_dbg_printf。
 *
 * USB 例化串口查看方法：装好 USB 驱动后设备管理器会出现 2 个口，其中一个是
 * "USB 例化串口"(非 AT 口)，用串口工具打开它即可看到下面这些日志。
 * 注意：打开后需先随便发一个字节(敲个回车)做波特率适配，模组才会往外输出。
 */
#ifndef __LOC_DBG_H__
#define __LOC_DBG_H__

void loc_dbg_init(void);                       /* 初始化(建锁 + 激活 USB 例化串口) */
void loc_dbg_printf(const char *fmt, ...);     /* 双路输出一行日志(受总开关 gate) */

/* 串口日志总开关：服务端可远程控制并由 loc_cfg 持久化(见 loc_cfg log_en)。
   关闭后 loc_dbg_printf 直接返回(不占用串口/CPU)。默认开启，开机加载持久值后应用。 */
void loc_dbg_set_enabled(int on);
int  loc_dbg_get_enabled(void);

#endif /* __LOC_DBG_H__ */
