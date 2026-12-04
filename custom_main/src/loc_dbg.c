/**
 * @file    loc_dbg.c
 * @brief   双路调试输出：物理 DEBUG 口 + USB 例化串口
 */
#include <stdint.h>
#include <stdarg.h>
#include <stdio.h>

#include "cm_os.h"
#include "cm_sys.h"
#include "cm_usb.h"

#include "loc_dbg.h"

static osMutexId_t s_mtx = NULL;
static char        s_buf[160];   /* 共享缓冲，由 s_mtx 保护 */

/* 串口日志总开关(1=输出 0=静默)。默认 1(开机加载持久配置前保持当前行为)；
   loc_cfg 加载后由 loc_dbg_set_enabled(loc_cfg_get_log_en()) 应用，之后可被服务端远程改。 */
static volatile int s_log_en = 1;

void loc_dbg_set_enabled(int on) { s_log_en = on ? 1 : 0; }
int  loc_dbg_get_enabled(void)   { return s_log_en; }

/* 注册此回调以激活 USB 例化串口(usb2com) 子系统；这里只需空实现 */
static void usb_status_cb(int32_t evt)
{
    (void)evt;
}

void loc_dbg_init(void)
{
    s_mtx = osMutexNew(NULL);
    cm_usb2com_register_status_cb(usb_status_cb);
}

void loc_dbg_printf(const char *fmt, ...)
{
    if (!s_log_en) return;   /* 总开关关闭：直接静默，不占锁/不写串口 */

    if (s_mtx != NULL) osMutexAcquire(s_mtx, osWaitForever);

    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(s_buf, sizeof(s_buf) - 2, fmt, ap);
    va_end(ap);

    if (n > 0)
    {
        /* 留出末尾 \r\n 两字节：截断时钳到 sizeof-3，使 s_buf[n] 覆盖 vsnprintf 的 '\0'，
           避免 USB 输出在内容与 \r\n 之间夹带一个 '\0' 字节。 */
        if (n > (int)sizeof(s_buf) - 3) n = (int)sizeof(s_buf) - 3;

        /* 1) 物理 DEBUG 口（cm_log_printf 有效上限约 108 字节，显式截断到 108 避免依赖底层丢弃） */
        cm_log_printf(0, "%.108s", s_buf);

        /* 2) USB 例化串口，补 \r\n 便于串口工具换行显示（USB 未连接时返回负值，无害） */
        s_buf[n]     = '\r';
        s_buf[n + 1] = '\n';
        cm_usb2com_send_data(s_buf, n + 2);
    }

    if (s_mtx != NULL) osMutexRelease(s_mtx);
}
