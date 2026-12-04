
#include "custom_main.h"
#include "cm_os.h"
#include "loc_dbg.h"
#include "loc_diag.h"
#include "loc_net.h"
#include "loc_mqtt.h"
#include "loc_cfg.h"
#include "loc_status.h"
#include "loc_ntp.h"
#include "loc_agnss.h"
#include "loc_id.h"
#include "loc_at.h"
#include "loc_locaux.h"
#include "loc_led.h"
#include "loc_ota.h"
#include "loc_pm.h"
#include "app_version.h"

/* ============================================================
 * 模块排查开关：1=启用 0=禁用
 * 无限重启排查方法：
 *   1) 先把下面除 DBG 外全部设 0，重编烧录 —— 若不再重启，说明问题在被关掉的模块里
 *   2) 然后从上到下逐个改回 1、重编烧录，哪个一开就重启，问题就在它
 *   也可直接看串口：每个模块启动前会打印 "[APP] start xxx"，
 *   重启前最后打印的那条的【下一个】模块即为崩溃点
 * ============================================================ */
#define EN_LED      1   /* loc_led_init   网络状态灯(GPIO4直驱PIN16)，含上电自检常亮1s */
#define EN_CFG      1   /* loc_cfg_load   读flash配置 */
#define EN_DIAG     1   /* loc_diag_start 打开GNSS+NMEA+诊断 */
#define EN_NET      1   /* loc_net_start  网络维护 */
#define EN_NTP      1   /* loc_ntp_start  NTP校时 */
#define EN_AGNSS    1   /* loc_agnss_start AGNSS辅助定位(联网下载星历,加速首次定位) */
#define EN_MQTT     1   /* loc_mqtt_start MQTT上报 */
#define EN_STATUS   1   /* loc_status_start 硬件状态上报 */
#define EN_LOCAUX   1   /* loc_locaux_start 基站/WiFi辅助定位(手动触发) */
#define EN_OTA      1   /* loc_ota_start   OTA 自下载升级 worker(cm_ota，走 cm_httpclient) */

#define STEP(name)  do { loc_dbg_printf("[APP] start " name); osDelay(200/5); } while (0)

/*
 * 所有初始化都放在这个任务里执行。
 * 注意：cm_opencpu_entry 是程序主入口，禁止在其中做阻塞操作
 * （如 cm_gnss_open 会阻塞），否则会卡住系统启动流程、导致后续任务起不来。
 */
static void app_start_task(void *arg)
{
    (void)arg;

    loc_dbg_init();    /* 双路日志（物理DEBUG口 + USB例化串口），必须最先 */
    loc_dbg_printf("[APP] ===== boot, init modules =====");
    loc_dbg_printf("[APP] fw=%s build=%s", APP_FW_VERSION, APP_FW_BUILD);

    loc_id_init();     /* 读取SN、构建设备ID与各topic，须在 mqtt/status 之前 */
    loc_at_init();     /* AT/modem/GNSS 串行化锁，须在任何查询任务启动前 */

#if EN_LED
    STEP("led");    loc_led_init();   /* 网络灯：复用 PIN16=GPIO4，含上电自检常亮1s */
#endif

#if EN_CFG
    STEP("cfg");    loc_cfg_load();
    loc_dbg_set_enabled(loc_cfg_get_log_en());   /* 应用持久化的串口日志总开关(重启沿用上次设置) */
#endif
#if EN_DIAG
    STEP("diag");   loc_diag_start();
#endif
#if EN_NET
    STEP("net");    loc_net_start();
#endif
#if EN_NTP
    STEP("ntp");    loc_ntp_start();
#endif
#if EN_AGNSS
    STEP("agnss");  loc_agnss_start();   /* 须在 diag(开GNSS) 与 net 之后 */
#endif
#if EN_MQTT
    STEP("mqtt");   loc_mqtt_start();
#endif
#if EN_STATUS
    STEP("status"); loc_status_start();
#endif
#if EN_LOCAUX
    STEP("locaux"); loc_locaux_start();   /* 须在 net/mqtt 之后 */
#endif
#if EN_OTA
    STEP("ota");    loc_ota_start();      /* OTA 自下载升级 worker，须在 net/mqtt 之后 */
#endif

    /* 省电管理：必须在上述周期任务全部启动之后（注册 RTC/短信/来电/电源键唤醒源 +
       cm_pm_init + 建 PM 线程）。默认 P0，行为与改造前一致；档位由 cmd/config 远程驱动。 */
    STEP("pm");     loc_pm_start();

    loc_dbg_printf("[APP] ===== all modules started =====");
    while (1) { osDelay(10000 / 5); }
}

int cm_opencpu_entry(void *param)
{
    (void)param;
    osThreadAttr_t attr = {0};
    attr.name       = "app";   /* ML307C 线程名 ≤5 字符 */
    attr.stack_size = 8 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)app_start_task, NULL, &attr);
    return 0;
}
