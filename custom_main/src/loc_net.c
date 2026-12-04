/**
 * @file    loc_net.c
 * @brief   网络维护 + 使能板载网络状态灯（APN 交给模组/核心网默认）
 *
 * 流程（参考 examples/network/src/network.c）：
 *   1. 打开 CFUN
 *   2. 网络灯由 loc_led 模块用 GPIO4(PIN16)直驱（OpenCPU 下此脚是 GPIO 非 NETLIGHT，AT+MLED 无效）
 *   3. 等待 SIM 就绪（cm_modem_get_cpin >= 0）
 *   4. 等待网络注册（CEREG state 1 或 5）
 *   5. 等待 PDP 激活（cm_modem_get_pdp_state(1) == 1）
 *   6. 循环监测，断网自动重连
 * APN：不再按 ICCID 手动设置，统一按普通卡处理，走模组默认/核心网签约默认 APN。
 *      私网卡亦然——核心网 HSS 已配 default_apn=internet，UE 发空 APN 时由网络兜底。
 * 注：NET 灯只反映网络状态（由模组底层自动驱动）；GNSS/信号/电量等诊断走 loc_diag 串口日志。
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>

#include "cm_os.h"
#include "cm_sys.h"
#include "cm_modem.h"
#include "cm_pm.h"

#include "loc_net.h"
#include "loc_dbg.h"
#include "loc_at.h"
#include "loc_led.h"
#include "loc_pm.h"

#define NET_WAIT_SIM_S            10
#define NET_WAIT_REG_S            300
#define NET_WAIT_ACT_S            60
#define NET_CHECK_PERIOD_S        10

static volatile bool s_net_ready    = false;
static volatile bool s_maintenance  = false;   /* WiFiScan 等场景接管射频时置1，监测环让位 */

void loc_net_set_maintenance(bool on)
{
    s_maintenance = on;
    if (on) s_net_ready = false;   /* 进入维护即视为网络不可用 */
    loc_dbg_printf("[NET] maintenance=%d", (int)on);
}

bool loc_net_in_maintenance(void) { return s_maintenance; }

/* 以下 wait_* 轮询：每次 cm_modem_* 调用都用 AT 锁包住(短持锁)，osDelay 在锁外 */
static bool wait_sim_ready(uint16_t timeout_s)
{
    for (uint16_t i = 0; i < timeout_s; i++)
    {
        loc_at_lock();
        int ok = (cm_modem_get_cpin() >= 0);
        loc_at_unlock();
        if (ok) return true;
        osDelay(200);   /* 1s */
    }
    return false;
}

static bool wait_register(uint16_t timeout_s)
{
    cm_cereg_state_t st = {0};
    for (uint16_t i = 0; i < timeout_s; i++)
    {
        if (s_maintenance) return false;   /* 维护(WiFi 关射频)期间让位，勿再动通道 */
        loc_at_lock();
        int ok = (cm_modem_get_cereg_state(&st) == 0 && (st.state == 1 || st.state == 5));
        loc_at_unlock();
        if (ok) return true;
        osDelay(200);
    }
    return false;
}

static bool wait_active(uint16_t timeout_s)
{
    for (uint16_t i = 0; i < timeout_s; i++)
    {
        if (s_maintenance) return false;   /* 维护期间让位 */
        loc_at_lock();
        int ok = (cm_modem_get_pdp_state(1) == 1);
        loc_at_unlock();
        if (ok) return true;
        osDelay(200);
    }
    return false;
}

static void loc_net_task(void *arg)
{
    (void)arg;

    loc_at_lock();
    if (cm_modem_get_cfun() != 1) cm_modem_set_cfun(1);
    loc_at_unlock();

    /* 网络灯由 loc_led 模块用 GPIO4(PIN16) 直驱，此处不再发 AT+MLED(OpenCPU 下该脚是 GPIO，MLED 无效) */

    if (!wait_sim_ready(NET_WAIT_SIM_S))
    {
        loc_dbg_printf("[NET] no SIM");
        loc_led_set_fault(1);        /* 无 SIM → 故障(极快闪) */
    }

    wait_register(NET_WAIT_REG_S);

    if (wait_active(NET_WAIT_ACT_S))
    {
        s_net_ready = true;
        loc_led_set_net(1);          /* 已联网 */
        loc_led_set_fault(0);        /* 清故障 */
        loc_dbg_printf("[NET] PDP actived");
    }
    else
    {
        loc_led_set_fault(1);        /* PDP 激活失败 → 故障 */
        loc_dbg_printf("[NET] PDP active fail");
    }

    /* 监测 + 断网重连 */
    cm_cereg_state_t st = {0};
    int fail_cnt = 0;   /* 连续恢复失败次数，用于升级到 CFUN 0/1 乃至重启 */
    while (1)
    {
        /* 维护模式(如 WiFiScan 关射频期间)：监测环完全让位，不查询/不重连/不动 CFUN */
        if (s_maintenance)
        {
            osDelay(1000 / 5);   /* 1s 轮询是否退出维护 */
            continue;
        }

        loc_at_lock();
        bool ok = (cm_modem_get_cereg_state(&st) == 0 &&
                   (st.state == 1 || st.state == 5) &&
                   cm_modem_get_pdp_state(1) == 1);
        loc_at_unlock();

        if (ok)
        {
            fail_cnt = 0;
            if (!s_net_ready)
            {
                s_net_ready = true;
                loc_led_set_net(1);
                loc_led_set_fault(0);
                loc_dbg_printf("[NET] re-actived");
            }
        }
        else
        {
            if (s_net_ready)
            {
                s_net_ready = false;
                loc_led_set_net(0);   /* 掉网 → 未联网(慢闪)，重连中不算故障 */
                loc_dbg_printf("[NET] deactived");
            }

            if (s_maintenance) { osDelay(1000 / 5); continue; }   /* 维护中不动 CFUN */

            fail_cnt++;
            /* 升级式恢复：官方 network 示例指出"模组不会自动重新搜网"，PDP 激活失败可
               CFUN=0/1 重驻或复位。连续失败 >=2 次先 CFUN 0->1 强制重搜网，>=4 次仍
               不行则重启兜底，避免欠费恢复等场景永久离线。 */
            if (fail_cnt >= 4)
            {
                loc_dbg_printf("[NET] recover failed x%d, reboot", fail_cnt);
                osDelay(500 / 5);   /* 让日志发出 */
                cm_pm_reboot();
            }

            loc_at_lock();
            if (!s_maintenance)
            {
                if (fail_cnt >= 2)          /* 强制重新搜网/驻网 */
                {
                    cm_modem_set_cfun(0);
                    loc_at_unlock();
                    osDelay(1000 / 5);
                    loc_at_lock();
                }
                if (!s_maintenance && cm_modem_get_cfun() != 1)
                    cm_modem_set_cfun(1);
            }
            loc_at_unlock();

            wait_register(NET_WAIT_REG_S);   /* 内部逐次加锁；维护时提前返回 */
            if (wait_active(NET_WAIT_ACT_S))
            {
                s_net_ready = true;
                loc_led_set_net(1);
                loc_led_set_fault(0);
                fail_cnt = 0;
            }
        }

        loc_pm_pace_bg(PM_T_NET, NET_CHECK_PERIOD_S);   /* P0 等价 osDelay；休眠 park(注册态由模组 DRX 维持) */
    }
}

void loc_net_start(void)
{
    osThreadAttr_t attr = {0};
    attr.name       = "net";
    attr.stack_size = 4 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_net_task, NULL, &attr);
}

bool loc_net_is_ready(void)
{
    return s_net_ready;
}

bool loc_net_wait_ready(uint32_t timeout_s)
{
    for (uint32_t i = 0; i < timeout_s; i++)
    {
        if (s_net_ready) return true;
        osDelay(200);   /* 1s */
    }
    return s_net_ready;
}
