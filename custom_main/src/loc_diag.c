/**
 * @file    loc_diag.c
 * @brief   串口诊断输出 + GNSS/NMEA
 *
 * 所有诊断信息走 cm_log_printf（调试口，即接串口模块 TX/RX 能看到日志的那个口）。
 * 注意 cm_log_printf 单条有长度限制（约 108 字节有效），故：
 *   - 诊断信息分多条短日志输出；
 *   - GNSS 输出 RMC/GGA/GSA/GSV 四类(供轮询取完整定位)，NMEA 回调订阅 GSV+GSA
 *     且回调内仅做纯内存统计、不逐句串口打印（避免拖慢 SDK 上报线程）；
 *   - 经纬度用整数法打印（不依赖 newlib-nano 的 %f 浮点 printf）。
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>
#include <stdlib.h>
#include <stdio.h>

#include "cm_os.h"
#include "cm_sys.h"
#include "cm_sim.h"
#include "cm_adc.h"
#include "cm_gnss.h"
#include "cm_modem_info.h"

#include "loc_diag.h"
#include "loc_net.h"
#include "loc_dbg.h"
#include "loc_at.h"
#include "loc_led.h"
#include "loc_pm.h"
#include "loc_agnss.h"   /* loc_agnss_state / loc_agnss_data_valid: gpsdiag 星历诊断 */

#define DIAG_PERIOD_S       10           /* 诊断日志([DIAG])打印周期，秒 */
#define LED_WEAK_RSRP_DBM   (-105)       /* RSRP 低于此值视为信号弱(网络灯双闪) */
#define GNSS_NMEA_CYCLE_S   1            /* NMEA/定位更新周期，秒（范围1-60，1=最快1Hz） */
#define DIAG_WEAK_RSRP_DBM  (-105)   /* 弱信号阈值(dBm)，低于此值点亮"信号弱" */

/****************************************************************************
 * GSV 解析：按星座统计 可见数/有信号数/最强信噪比，供 gpsdiag 命令读取
 ****************************************************************************/
enum { CON_GPS = 0, CON_BDS, CON_GLO, CON_QZSS, CON_GAL, CON_NUM };

typedef struct { uint8_t view; uint8_t trk; uint8_t snr; } sat_stat_t;
static volatile sat_stat_t s_view[CON_NUM];   /* 单写者(NMEA回调) */

/* 取第 idx 个逗号字段(0基)写入 out；遇 '*'/换行/结尾终止。成功返回1 */
static int nmea_field(const char *s, int idx, char *out, int outsz)
{
    int f = 0;
    const char *p = s;
    while (f < idx && *p) { if (*p == ',') f++; p++; }
    if (f != idx) { out[0] = '\0'; return 0; }
    int i = 0;
    while (*p && *p != ',' && *p != '*' && *p != '\r' && *p != '\n' && i < outsz - 1)
        out[i++] = *p++;
    out[i] = '\0';
    return 1;
}

/* 按 talker 前缀判断星座；GN(混合)/未知返回 -1 */
static int gsv_con(const char *s)
{
    if (s[0] != '$' || s[1] == '\0' || s[2] == '\0') return -1;
    char a = s[1], b = s[2];
    if (a == 'G' && b == 'P') return CON_GPS;
    if ((a == 'B' && b == 'D') || (a == 'G' && b == 'B')) return CON_BDS;
    if (a == 'G' && b == 'L') return CON_GLO;
    if ((a == 'G' && b == 'Q') || (a == 'P' && b == 'Q')) return CON_QZSS;
    if (a == 'G' && b == 'A') return CON_GAL;
    return -1;
}

/* 解析一句 GSV：$xxGSV,<总句>,<本句>,<可见数>,{prn,elev,azim,snr}x4,...*cs */
static void parse_gsv(const char *s)
{
    int con = gsv_con(s);
    if (con < 0) return;

    char f[16];
    int msgnum = nmea_field(s, 2, f, sizeof(f)) ? atoi(f) : 0;
    int inview = nmea_field(s, 3, f, sizeof(f)) ? atoi(f) : 0;

    if (msgnum <= 1)   /* 该星座一轮 GSV 的首句：重置本轮统计 */
    {
        s_view[con].view = (uint8_t)inview;
        s_view[con].trk  = 0;
        s_view[con].snr  = 0;
    }
    else
    {
        s_view[con].view = (uint8_t)inview;
    }

    /* 本句最多 4 颗星，SNR 在每组第 4 个字段(field 4 + g*4 + 3) */
    for (int g = 0; g < 4; g++)
    {
        if (nmea_field(s, 4 + g * 4 + 3, f, sizeof(f)) && f[0] >= '0' && f[0] <= '9')
        {
            int v = atoi(f);
            if (v > 0)
            {
                if (s_view[con].trk < 255) s_view[con].trk++;
                if (v > s_view[con].snr) s_view[con].snr = (uint8_t)v;
            }
        }
    }
}

/****************************************************************************
 * 【GSA统一】GSA 解析：权威定位模式(1=未定位 2=2D 3=3D) + 使用中卫星总数
 *
 * 背景：cm_gnss_get_location_info() 的 fix/nsat 语义在 ML307A/ML307C 上不一致
 * (A 为 GGA 质量指示、分不出 2D/3D 且 nsat 明显偏小；C 为 GSA 模式)。NMEA GSA
 * 语句由接收机引擎直接输出、跨平台同义，是 2D/3D 与解算星数的唯一权威来源。
 * 本段代码与 ML307A 工程完全一致(通用模块)，勿单侧修改。
 *
 * 聚合：多星座联合定位时每个 epoch 输出多条 GSA(每星座一条，各列最多 12 颗
 * 使用中卫星)。以 >500ms 间隔为 epoch 边界：新 epoch 首条到达时把上一 epoch
 * 的累加值(模式取最大、星数求和)发布为对外快照；快照 >5s 未更新视为过期。
 * 单写者(NMEA 回调)写、读者只读快照，无锁。tick 按本工程 5ms/tick 约定换算。
 ****************************************************************************/
static volatile int      s_gsa_mode     = 0;  /* 快照:定位模式 1/2/3(0=尚无数据) */
static volatile int      s_gsa_used     = 0;  /* 快照:使用中卫星总数(各GSA行加总) */
static volatile uint32_t s_gsa_pub_tick = 0;  /* 快照发布时刻(内核tick,0=从未发布) */
static uint32_t s_gsa_last_tick = 0;          /* 最近一条GSA到达时刻(仅回调内使用) */
static int      s_gsa_acc_mode  = 0;          /* 当前epoch累加:模式最大值 */
static int      s_gsa_acc_used  = 0;          /* 当前epoch累加:使用星数之和 */

/* 解析一句 GSA：$xxGSA,<M/A>,<mode>,{sv}x12,PDOP,HDOP,VDOP[,systemId]*cs */
static void parse_gsa(const char *s)
{
    char f[8];
    int mode = nmea_field(s, 2, f, sizeof(f)) ? atoi(f) : 0;
    if (mode < 1) return;                       /* 解析失败/空字段 */

    uint32_t now = osKernelGetTickCount();
    if (now - s_gsa_last_tick > (500 / 5))      /* >500ms:新epoch,先发布上一epoch */
    {
        if (s_gsa_acc_mode > 0)
        {
            s_gsa_mode     = s_gsa_acc_mode;
            s_gsa_used     = s_gsa_acc_used;
            s_gsa_pub_tick = now;
        }
        s_gsa_acc_mode = 0;
        s_gsa_acc_used = 0;
    }
    s_gsa_last_tick = now;

    if (mode > s_gsa_acc_mode) s_gsa_acc_mode = mode;
    for (int i = 0; i < 12; i++)                /* 字段3..14:使用中卫星PRN,非空即计1 */
        if (nmea_field(s, 3 + i, f, sizeof(f)) && f[0] != '\0') s_gsa_acc_used++;
}

/* 读 GSA 快照:返回 0=无数据/过期(>5s) 1=未定位 2=2D 3=3D;*used 写入使用星数 */
static int gsa_snapshot(int *used)
{
    uint32_t pub = s_gsa_pub_tick;
    if (pub == 0 || (osKernelGetTickCount() - pub) > (5000 / 5)) return 0;
    if (used) *used = s_gsa_used;
    return s_gsa_mode;
}

/* 作废 GSA 快照与累加器。GNSS 关闭(loc_diag_gnss_power)时必须调用：否则快照在
   关闭后仍"新鲜"最长 5s，消费方会把"已定位"配上已失效的 struct 坐标透传成假点。 */
static void gsa_reset(void)
{
    s_gsa_pub_tick = 0;
    s_gsa_mode     = 0;
    s_gsa_used     = 0;
    s_gsa_acc_mode = 0;
    s_gsa_acc_used = 0;
}

/* NMEA 回调（运行于 SDK 上报上下文）：只做 parse_gsv/parse_gsa 这类纯内存操作，
   绝不在此加锁阻塞或做串口/USB 打印——官方警告频繁串口打印影响系统功能
   （如需原始 NMEA 调试，另起任务从环形缓冲输出）。 */
static void diag_nmea_cb(uint32_t type, const char *nmea, uint32_t len)
{
    (void)type;
    (void)len;
    if (strstr(nmea, "GSV") != NULL) parse_gsv(nmea);
    else if (strstr(nmea, "GSA") != NULL) parse_gsa(nmea);
}

/* 【GSA统一】定位模式字符串：入参为归一化模式(0=无定位 2=2D 3=3D，由
   loc_diag_fix_mode 产生)。 */
static const char *loc_fix_mode_str(int mode)
{
    return mode >= 3 ? "3d" : (mode == 2 ? "2d" : "none");
}

/* 【GSA统一】有效定位模式(对外统一入口)：GSA 权威快照优先，过期回落平台 struct
   判定。回落语义(GSA 统一段中唯一的 A/C 代码差异点)——ML307C 的 struct fix 实为 GSA 定位模式
   (1=未定位 2=2D 3=3D，与 cm_gnss.h 的 GPS/DGPS/PPS 注释不符，真机实证)，直接使用。 */
int loc_diag_fix_mode(const cm_gnss_location_info_t *gi, int got, int *used_out)
{
    int used = 0;
    int gsa  = gsa_snapshot(&used);
    if (gsa > 0)                              /* GSA 可用：权威值(1=未定位→0) */
    {
        if (used_out) *used_out = used;
        return (gsa >= 2) ? gsa : 0;
    }
    /* 回落：ML307C struct fix 即 GSA 模式，>=2 有效，直接映射 */
    int valid = (got && gi != NULL && gi->fix >= 2);
    if (used_out) *used_out = (got && gi != NULL) ? (int)gi->nsat : 0;
    if (!valid) return 0;
    return (gi->fix >= 3) ? 3 : 2;
}

/* 诊断:记录最近一次 GNSS 初始化各调用的返回码(由 diag_gnss_init 写入),经 gpsdiag 远程可读 */
static volatile int s_gnss_open_rc = -999, s_gnss_cfg_rc = -999, s_gnss_cb_rc = -999;

int loc_diag_build_diag(char *buf, int sz)
{
    cm_gnss_location_info_t gi = {0};
    loc_at_lock();
    int got = (cm_gnss_get_location_info(&gi) == 0);
    loc_at_unlock();

    int   rfix = got ? gi.fix  : 0;           /* 原始 struct fix(平台语义各异，诊断用) */
    float hdop = got ? gi.hdop : 0.0f;
    float lat  = got ? gi.latitude  : 0.0f;   /* 原始经纬度:判"是否已真定位" */
    float lon  = got ? gi.longitude : 0.0f;

    int used = 0;
    int mode = loc_diag_fix_mode(&gi, got, &used);  /* GSA 权威(过期回落 struct) */
    int gsa  = gsa_snapshot(NULL);                  /* GSA 原始快照(0=无数据/过期) */

    /* 星历诊断(远程判"到底有没有星历"):agm 0=无效/2=空 1=有效;agsz 辅助数据字节;
       agq cm_agnss_state_query 返回码(0=查询成功);agv 维护任务缓存的有效标志。 */
    int agm = -1; uint32_t agsz = 0;
    int agq = loc_agnss_state(&agm, &agsz);
    int agv = loc_agnss_data_valid();

    return snprintf(buf, sz,
        "{\"cmd\":\"gpsdiag\",\"ok\":true,\"fix\":\"%s\",\"rfix\":%d,\"gsa\":%d,\"lat\":%.6f,\"lon\":%.6f,\"used\":%d,\"hdop\":%.1f,"
        "\"gps\":{\"v\":%d,\"t\":%d,\"snr\":%d},"
        "\"bds\":{\"v\":%d,\"t\":%d,\"snr\":%d},"
        "\"glo\":{\"v\":%d,\"t\":%d,\"snr\":%d},"
        "\"qzss\":{\"v\":%d,\"t\":%d,\"snr\":%d},"
        "\"agm\":%d,\"agsz\":%u,\"agq\":%d,\"agv\":%d,"
        "\"open_rc\":%d,\"cfg_rc\":%d,\"cb_rc\":%d}",
        loc_fix_mode_str(mode), rfix, gsa, lat, lon, used, hdop,
        s_view[CON_GPS].view,  s_view[CON_GPS].trk,  s_view[CON_GPS].snr,
        s_view[CON_BDS].view,  s_view[CON_BDS].trk,  s_view[CON_BDS].snr,
        s_view[CON_GLO].view,  s_view[CON_GLO].trk,  s_view[CON_GLO].snr,
        s_view[CON_QZSS].view, s_view[CON_QZSS].trk, s_view[CON_QZSS].snr,
        agm, (unsigned)agsz, agq, agv,
        s_gnss_open_rc, s_gnss_cfg_rc, s_gnss_cb_rc);
}

/* GNSS 是否已成功打开；打开失败时 loc_diag_task 会周期重试 */
static volatile int s_gnss_ok = 0;

/* 打开并配置 GNSS。返回 0 成功、-1 失败(open 失败即定位器核心功能不可用)。 */
static int diag_gnss_init(void)
{
    loc_at_lock();   /* 与 net 等任务的 modem 查询串行化，避免底层通道争用 */

    /* 多系统联合定位 + AGNSS 加速首次定位（与 loc_mqtt 的定位上报共用同一 GNSS） */
    s_gnss_open_rc = cm_gnss_open(CM_GNSS_TYPE_GPS | CM_GNSS_TYPE_BDS | CM_GNSS_TYPE_QZSS | CM_GNSS_TYPE_GLO,
                                  CM_AGNSS_ENABLE);
    if (s_gnss_open_rc != 0)
    {
        loc_at_unlock();
        loc_dbg_printf("[DIAG] gnss open fail ret=%d", s_gnss_open_rc);
        return -1;
    }

    /* 输出仍开 RMC/GGA/GSA/GSV 四类，保证 cm_gnss_get_location_info 轮询到完整定位数据；
       仅回调订阅收窄为 GSV(见下)。 */
    uint32_t mask = CM_GNSS_NAME_RMC | CM_GNSS_NAME_GGA |
                    CM_GNSS_NAME_GSA | CM_GNSS_NAME_GSV;
    s_gnss_cfg_rc = cm_gnss_config(CM_GNSS_CONFIG_TYPE_NMEA_MASK, &mask);
    if (s_gnss_cfg_rc != 0)
        loc_dbg_printf("[DIAG] gnss cfg mask fail rc=%d", s_gnss_cfg_rc);

    /* NMEA/定位更新周期 = 1 秒（最快 1Hz） */
    uint32_t cycle = GNSS_NMEA_CYCLE_S;
    if (cm_gnss_config(CM_GNSS_CONFIG_TYPE_NMEA_CYCLE, &cycle) != 0)
        loc_dbg_printf("[DIAG] gnss cfg cycle fail");

    /* 【GSA统一】回调订阅 GSV(数星星) + GSA(权威定位模式/使用星数)：RMC/GGA 的坐标
       仍由 cm_gnss_get_location_info 轮询覆盖，无需经回调。 */
    s_gnss_cb_rc = cm_gnss_set_nmea_callback(diag_nmea_cb, CM_GNSS_NAME_GSV | CM_GNSS_NAME_GSA);
    if (s_gnss_cb_rc != 0)
        loc_dbg_printf("[DIAG] gnss set cb fail rc=%d", s_gnss_cb_rc);

    loc_at_unlock();
    return 0;
}

/* 把浮点经纬度拆成"符号 + 整数部分.小数6位"，避免依赖 %f。
   符号单独用 *neg 返回：整数部分为 0(如南纬/西经 -0.5) 时不能靠 *ip 带符号，否则丢负号。 */
static void split_deg(float v, int *neg, int *ip, int *fp)
{
    *neg = (v < 0.0f);
    if (v < 0.0f) v = -v;
    int i = (int)v;
    int f = (int)((v - (float)i) * 1000000.0f + 0.5f);
    if (f >= 1000000) { f -= 1000000; i += 1; }
    *ip = i;     /* 恒非负 */
    *fp = f;
}

static void loc_diag_task(void *arg)
{
    (void)arg;

    char iccid[21] = {0};
    char imei[16]  = {0};
    char sn[64]    = {0};

    /* 设备静态信息只读一次 */
    cm_sys_get_imei(imei);
    cm_sys_get_sn(sn);

    while (1)
    {
        /* GNSS 打开失败则周期重试：先 close 清残留半开状态(错误码952=已开启)再重开 */
        if (!s_gnss_ok)
        {
            loc_at_lock();
            cm_gnss_close();
            loc_at_unlock();
            s_gnss_ok = (diag_gnss_init() == 0);
            loc_dbg_printf("[DIAG] gnss re-init %s", s_gnss_ok ? "ok" : "fail");
        }

        /* 采集 modem/SIM/GNSS 信息：整批加锁串行化，避免与 net/status 任务争用底层通道 */
        cm_radio_info_t radio = {0};
        cm_gnss_location_info_t gi = {0};
        int rsrp_dbm = 0, rssi_dbm = 0, radio_ok = 0;
        uint32_t vbat = 0;

        loc_at_lock();
        loc_at_read_iccid(iccid, sizeof(iccid));
        if (cm_modem_info_radio(&radio) == 0)
        {
            radio_ok = 1;
            rsrp_dbm = (int)radio.rsrp - 140;   /* 整数 dBm（头文件 10*(x-140) 为 0.1dBm 表示） */
            rssi_dbm = (int)radio.rssi - 111;
        }
        cm_gnss_get_location_info(&gi);
        loc_at_unlock();

        /* 电量（VBAT 电压，单位 mv）：ADC 与 AT 通道无关，锁外读取 */
        cm_adc_vbat_read(&vbat);

        int lat_neg = 0, lat_i = 0, lat_f = 0, lon_neg = 0, lon_i = 0, lon_f = 0;
        split_deg(gi.latitude,  &lat_neg, &lat_i, &lat_f);
        split_deg(gi.longitude, &lon_neg, &lon_i, &lon_f);

        /* 分条输出，避免单条超长 */
        loc_dbg_printf("[DIAG] net=%s imei=%s", loc_net_is_ready() ? "true" : "false", imei);
        loc_dbg_printf("[DIAG] sn=%s", sn);
        loc_dbg_printf("[DIAG] iccid=%s vbat=%umv", iccid, (unsigned int)vbat);
        loc_dbg_printf("[DIAG] rsrp=%ddBm rssi=%ddBm(ok=%s)", rsrp_dbm, rssi_dbm, radio_ok ? "true" : "false");
        int dmode = loc_diag_fix_mode(&gi, 1, NULL);   /* 【GSA统一】归一化模式(0/2/3) */
        loc_dbg_printf("[DIAG] gnss fixed=%s mode=%d fix=%d sat=%d",
                       dmode >= 2 ? "true" : "false", dmode, gi.fix, gi.nsat);
        loc_dbg_printf("[DIAG] lat=%s%d.%06d lon=%s%d.%06d",
                       lat_neg ? "-" : "", lat_i, lat_f, lon_neg ? "-" : "", lon_i, lon_f);

        /* 更新网络灯状态：GNSS 定位(归一化 mode>=2 常亮) 与 信号弱(双闪)。 */
        loc_led_set_fix(dmode >= 2);
        loc_led_set_signal_weak(radio_ok && rsrp_dbm < LED_WEAK_RSRP_DBM);

        loc_pm_pace_bg(PM_T_DIAG, DIAG_PERIOD_S);   /* P0 等价 osDelay(DIAG_PERIOD_S)；休眠 park */
    }
}

void loc_diag_gnss_power(int on)
{
    if (on)
    {
        /* 打开(或重开)GNSS：先关残留再初始化，并置已开标志，避免 diag_task 又去重开。 */
        loc_at_lock();
        cm_gnss_close();
        loc_at_unlock();
        s_gnss_ok = (diag_gnss_init() == 0);
        loc_dbg_printf("[DIAG] gnss power on %s", s_gnss_ok ? "ok" : "fail");
    }
    else
    {
        loc_at_lock();
        cm_gnss_close();
        loc_at_unlock();
        gsa_reset();     /* 【GSA统一】关即作废快照，防 5s 残留期透传假"已定位" */
        s_gnss_ok = 0;   /* diag_task 休眠期被 park，不会据此自动重开 */
        loc_dbg_printf("[DIAG] gnss power off");
    }
}

void loc_diag_start(void)
{
    s_gnss_ok = (diag_gnss_init() == 0);   /* 失败则由 loc_diag_task 周期重试 */

    osThreadAttr_t attr = {0};
    attr.name       = "diag";
    attr.stack_size = 4 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_diag_task, NULL, &attr);
}
