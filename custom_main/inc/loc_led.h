/**
 * @file    loc_led.h
 * @brief   网络状态指示灯 (PIN16 / GPIO 直驱) 状态指示
 *
 * 各模块只更新自己关心的"状态标志"，LED 任务内部按优先级聚合成一种灯效：
 *   优先级（高->低）：故障 > 未联网 > 信号弱 > 搜星 > 已定位
 *   省电优先：越正常越省电(占空比越低)，越异常越快越醒目。
 *   - 故障(无SIM/PDP激活失败) : 极快闪   (亮100/灭100ms，最醒目)
 *   - 未联网(注册/激活中)     : 较快闪   (亮100/灭300ms)
 *   - 信号弱                  : 每~2.2s 三连闪
 *   - 已联网·未定位(搜星中)    : 每~2.2s 双连闪
 *   - 已联网·已定位(正常工作)  : 每~2.2s 单次短闪 (亮~200/灭2000ms)，最省电
 */
#ifndef __LOC_LED_H__
#define __LOC_LED_H__

void loc_led_init(void);                /* 初始化 LED(GPIO4/PIN16) 并启动指示任务 */
void loc_led_set_fault(int on);         /* 1=故障(无SIM/PDP激活失败) */
void loc_led_set_net(int on);           /* 1=已联网(PDP 已激活) */
void loc_led_set_signal_weak(int on);   /* 1=信号弱 */
void loc_led_set_fix(int on);           /* 1=GNSS 已定位 */

#endif /* __LOC_LED_H__ */
