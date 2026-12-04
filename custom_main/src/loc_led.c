/**
 * @file    loc_led.c
 * @brief   网络状态指示灯 —— GPIO 直驱 PIN16 (NETLIGHT)
 *
 * 改自原 PWM(PIN_74) 方案：网络灯由我们自己用 cm_gpio 驱动 PIN16，
 * 不再依赖模组的 AT+MLED 自动网络灯（loc_net.c 中已改为关闭它，释放该脚）。
 * 亮/灭 = GPIO 高/低电平；闪烁由 100ms 周期任务按"帧模式"播放（沿用原状态机）。
 *
 * ★★ 硬件参数（已据《OpenCPU资源综述》Table 4 + 硬件设计手册确认）★★
 *   PIN16 在 OpenCPU 模式下「复用功能1 = GPIO4」(开机初始电平0)，且【无 NETLIGHT 自动功能】，
 *   故网络灯必须由应用自己用 GPIO 驱动；AT+MLED 对该脚无效(那是 AT 版模组的功能)。
 *     LED_IOMUX_PIN  : CM_IOMUX_PIN_16（物理 PIN16）
 *     LED_IOMUX_FUNC : CM_IOMUX_FUNC_FUNCTION1（= 资源综述「复用功能1」）
 *     LED_GPIO_NUM   : CM_GPIO_NUM_4（PIN16 对应 GPIO4，不是 GPIO16！）
 *     LED_ACTIVE_HIGH: 点亮极性，取决于 NET_STA 外部电路，需自检确认
 *   验证：init 时上电常亮 1s。烧录后那 1s 灯亮=参数对；不亮先翻 LED_ACTIVE_HIGH 重烧；
 *   仍不亮则查 NET_STA 驱动电路（NETLIGHT VOH 仅 1.8V 弱驱动，若无三极管放大可能点不亮）。
 */
#include <stdint.h>

#include "cm_os.h"
#include "cm_gpio.h"
#include "cm_iomux.h"

#include "loc_led.h"
#include "loc_pm.h"

/* ====== 硬件相关：需实测确认（详见文件头注释）====== */
#define LED_IOMUX_PIN       CM_IOMUX_PIN_16          /* 物理 PIN16 */
#define LED_IOMUX_FUNC      CM_IOMUX_FUNC_FUNCTION1  /* 资源综述「复用功能1」 */
#define LED_GPIO_NUM        CM_GPIO_NUM_4            /* PIN16=GPIO4（资源综述 Table 4 实证，非 GPIO16） */
#define LED_ACTIVE_HIGH     1                        /* 1=高电平点亮 0=低电平点亮（看 NET_STA 接法，自检确认） */
/* =================================================== */

#define LED_TICK_MS         50           /* 状态机每帧 50ms（亮时间较原100ms砍半；灭帧数已×2以保持灭时间不变）*/
#define LED_SELFTEST_MS     1000         /* 上电自检常亮时长 */

/* 状态标志：由其它模块更新，LED 任务按优先级聚合 */
static volatile int s_fault = 0;
static volatile int s_net   = 0;
static volatile int s_weak  = 0;
static volatile int s_fix   = 0;

/* 闪烁参数化：每个周期先做 pulses 次(亮 on_ms / 灭 gap_ms)，再灭到 period_ms 结束。
   设计：亮很短(省电+短促)，每 5s 一个周期(频率低)，用连闪次数区分状态——
   越正常闪越少(已定位仅1闪)，越异常闪越多。
   故障态例外：period_ms=0 表示不做长间隔 -> 持续快闪，最醒目。
   优先级(高->低)：故障 > 未联网 > 信号弱 > 搜星 > 已定位。 */
typedef struct {
    uint16_t on_ms;      /* 每次点亮时长 */
    uint16_t gap_ms;     /* 连闪内两次之间的灭 */
    uint8_t  pulses;     /* 连闪次数 */
    uint16_t period_ms;  /* 整个周期(含末尾长灭)；0=持续按 on/gap 快闪 */
} led_pat_t;

static const led_pat_t PAT_FAULT  = { 40,  60, 1,    0 };  /* 故障：持续极快闪(40/60ms)，最醒目 */
static const led_pat_t PAT_NONET  = { 40, 200, 4, 5000 };  /* 未联网：每5s 四连闪 */
static const led_pat_t PAT_WEAK   = { 25, 200, 3, 5000 };  /* 信号弱：每5s 三连闪，亮25ms */
static const led_pat_t PAT_SEARCH = { 25, 200, 2, 5000 };  /* 搜星：每5s 双连闪，亮25ms */
static const led_pat_t PAT_ON     = { 25, 200, 1, 5000 };  /* 已定位(正常)：每5s 单闪，亮25ms，最省电 */

static void led_output(int on)
{
    cm_gpio_level_e lvl;
#if LED_ACTIVE_HIGH
    lvl = on ? CM_GPIO_LEVEL_HIGH : CM_GPIO_LEVEL_LOW;
#else
    lvl = on ? CM_GPIO_LEVEL_LOW : CM_GPIO_LEVEL_HIGH;
#endif
    cm_gpio_set_level(LED_GPIO_NUM, lvl);
}

/* 采样当前状态标志，用于长灭期间检测状态变化以提前响应 */
static int led_state_key(void)
{
    return (s_fault << 3) | (s_net << 2) | (s_weak << 1) | s_fix;
}

static void loc_led_task(void *arg)
{
    (void)arg;

    while (1)
    {
        /* 省电：非 P0(休眠)时熄灯并 park，避免每帧唤醒 CPU(LED 是最密集的 sleep 阻碍)。
           回 P0 时 PM 释放本任务门，恢复正常指示。 */
        if (loc_pm_get_mode() != LOC_PM_P0)
        {
            led_output(0);
            loc_pm_pace_bg(PM_T_LED, 3600);   /* 休眠期 park；参数无意义(sleeping 走 park 分支) */
            continue;
        }

        const led_pat_t *p;
        if      (s_fault)   p = &PAT_FAULT;
        else if (!s_net)    p = &PAT_NONET;
        else if (s_weak)    p = &PAT_WEAK;
        else if (!s_fix)    p = &PAT_SEARCH;
        else                p = &PAT_ON;

        int key = led_state_key();
        uint32_t used = 0;

        /* 连闪 pulses 次 */
        for (uint8_t i = 0; i < p->pulses; i++)
        {
            led_output(1); osDelay(p->on_ms  / 5); used += p->on_ms;
            led_output(0); osDelay(p->gap_ms / 5); used += p->gap_ms;
        }

        /* 末尾长灭：凑够 period_ms。分 100ms 小片睡，期间状态一变即提前进入下一轮 */
        uint32_t rest = (p->period_ms > used) ? (p->period_ms - used) : 0;
        while (rest > 0)
        {
            uint32_t d = (rest > 100) ? 100 : rest;
            osDelay(d / 5);
            rest -= d;
            if (led_state_key() != key) break;   /* 状态变化，立即重选灯效 */
        }
    }
}

void loc_led_init(void)
{
    /* 1. 引脚复用为 GPIO（cm_gpio_init 前必须先设复用）*/
    cm_iomux_set_pin_func(LED_IOMUX_PIN, LED_IOMUX_FUNC);

    /* 2. 配置为推挽输出 */
    cm_gpio_cfg_t cfg = {
        .direction = CM_GPIO_DIRECTION_OUTPUT,
        .pull      = CM_GPIO_PULL_NONE,
    };
    cm_gpio_init(LED_GPIO_NUM, &cfg);

    /* 3. 上电自检：常亮 1s，便于现场确认参数是否正确 */
    led_output(1);
    osDelay(LED_SELFTEST_MS / 5);
    led_output(0);

    osThreadAttr_t attr = {0};
    attr.name       = "led";
    attr.stack_size = 2 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_led_task, NULL, &attr);
}

void loc_led_set_fault(int on)       { s_fault = on; }
void loc_led_set_net(int on)         { s_net   = on; }
void loc_led_set_signal_weak(int on) { s_weak  = on; }
void loc_led_set_fix(int on)         { s_fix   = on; }
