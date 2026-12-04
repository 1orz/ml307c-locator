/**
 * @file    loc_agnss.c
 * @brief   AGNSS 辅助定位：联网下载星历加速首次定位(TTFF) + 缓存复用省流量
 *
 * 全程使用 SDK 封装接口(cm_gnss / cm_agnss_*)，不使用原生/虚拟 AT。
 *
 * == 缓存复用(省流量) ==
 *   星历由 SDK 下载并存于"模组 NV"，有效期 120min，且【重启后依然保留】。
 *   cm_agnss_state_query() 会返回当前有效性 + 更新时间(yymmddhhmmss)。
 *   因此无需自管文件：直接用模组返回的更新时间判断是否复用——
 *     - 数据有效 且 距更新时间 < 缓存时长(loc_cfg agnss_cache_min) -> 复用，不下载；
 *     - 否则重新下载。
 *   这样"没过期就复用、连重启也省"全部成立，且不碰文件系统(避免与 loc_buf/
 *   loc_cfg 在不同任务并发读写 LittleFS 的风险)。
 *   缓存时长可被下行命令远程设置(0~120 分钟)：0 = 关闭 AGNSS(不下载，不耗流量)。
 *
 * 依赖：GNSS 须已 open(loc_diag，含 CM_AGNSS_ENABLE) 且网络(PDP)已激活(loc_net)。
 *       年龄判断需要 RTC(NTP 校时后)；时间不可信时退化为"只要模组报有效就复用"。
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>

#include "cm_os.h"
#include "cm_rtc.h"
#include "cm_gnss.h"

#include "loc_agnss.h"
#include "loc_net.h"
#include "loc_cfg.h"
#include "loc_dbg.h"
#include "loc_at.h"
#include "loc_pm.h"

/****************************************************************************
 * 配置项
 ****************************************************************************/
#define LOC_AGNSS_RETRY_S       60      /* 下载失败/超时后的重试间隔(秒) */
#define LOC_AGNSS_WAIT_S        90      /* 单次下载等待回调的超时(秒) */
#define LOC_AGNSS_RECHECK_S     300     /* 复用/关闭期内的轮询间隔(秒) */
#define LOC_AGNSS_RTC_VALID     1700000000u  /* RTC 大于此值才视为已校时(≈2023) */

/*
 * 参考坐标(粗略初始位置)：注入后可在星历基础上进一步缩短首次定位时间。
 * 过去这里是编译期硬编码固定城市坐标(默认关闭)——异地部署/漫游会注错种子，故弃用。
 * 现改为【运行时由服务器下发实时坐标】：设备把基站/WiFi 原始数据发到 locinfo，服务器
 * 经高德解析出 WGS-84 坐标后用 {"cmd":"seed","lat":..,"lon":..} 下发，命令处理
 * (loc_mqtt.c)调用本文件 loc_agnss_inject_refloc() 注入。实时 LBS 种子随设备当前位置
 * 而变，天然规避了硬编码坐标漂到异地的问题。mode 固定 2：ML307C 仅支持“定位成功后自动
 * 更新为真实位置”，且参考坐标不写 NV、断电不保留(靠每次重新下发/注入)。
 */

/* 节拍换算：本工程约定 1s = (1000/5) 个 tick(5ms/tick) */
#define TICKS_PER_S             (1000 / 5)

/****************************************************************************
 * Private Data
 ****************************************************************************/
static osSemaphoreId_t  s_done       = NULL;   /* 下载完成信号(回调释放) */
static volatile int     s_last_valid = 0;      /* 最近一次下载回调结果是否"有效" */
static volatile int     s_data_valid = 0;      /* 当前辅助数据是否有效(供定位包 ag 字段) */

/****************************************************************************
 * 时间换算
 ****************************************************************************/
/* UTC 年月日时分秒 -> Unix 秒(Howard Hinnant 公历算法，纯整数，不依赖 mktime) */
static uint32_t ymdhms_to_epoch(int yy, int mo, int dd, int hh, int mi, int ss)
{
    int y = 2000 + yy;
    y -= (mo <= 2);
    int era = (y >= 0 ? y : y - 399) / 400;
    unsigned yoe = (unsigned)(y - era * 400);
    unsigned doy = (153u * (unsigned)(mo + (mo > 2 ? -3 : 9)) + 2) / 5 + (unsigned)dd - 1;
    unsigned doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    long days = (long)era * 146097 + (long)doe - 719468;
    return (uint32_t)(days * 86400L + hh * 3600 + mi * 60 + ss);
}

/* 解析 "yymmddhhmmss"(12位)为 Unix 秒；失败返回 0 */
static uint32_t parse_agnss_time(const char *t)
{
    if (t == NULL) return 0;
    for (int i = 0; i < 12; i++)
        if (t[i] < '0' || t[i] > '9') return 0;
#define D2(p) ((t[p] - '0') * 10 + (t[p + 1] - '0'))
    int yy = D2(0), mo = D2(2), dd = D2(4), hh = D2(6), mi = D2(8), ss = D2(10);
#undef D2
    if (mo < 1 || mo > 12 || dd < 1 || dd > 31 || hh > 23 || mi > 59 || ss > 59) return 0;
    return ymdhms_to_epoch(yy, mo, dd, hh, mi, ss);
}

/****************************************************************************
 * AGNSS 回调 / 查询
 ****************************************************************************/
static void agnss_update_cb(cm_agnss_update_result_e mode, const char *update_time, uint32_t size)
{
    s_last_valid = (mode == CM_AGNSS_UPDATE_VALID) ? 1 : 0;
    loc_dbg_printf("[AGNSS] update cb: mode=%d time=%s size=%u",
                   (int)mode, update_time ? update_time : "", (unsigned int)size);
    if (s_done) osSemaphoreRelease(s_done);
}

/*
 * 查询模组辅助数据状态。
 * 返回：1-有效  0-无效/空/查询失败
 * 若有效且能解析更新时间，*age_s 写入"距更新的秒数"(无法判断则写 0xFFFFFFFF)
 */
static int agnss_query(uint32_t *age_s)
{
    cm_agnss_update_result_e m = CM_AGNSS_UPDATE_INVALID;
    char     t[24] = {0};
    uint32_t sz    = 0;

    if (age_s) *age_s = 0xFFFFFFFFu;

    /* update_time 长度按手册固定 14 字节；与 modem 查询共用底层通道，加锁串行化 */
    loc_at_lock();
    int qret = cm_agnss_state_query(&m, t, 14, &sz);
    loc_at_unlock();
    if (qret != 0)
    {
        loc_dbg_printf("[AGNSS] state query fail");
        return 0;
    }
    loc_dbg_printf("[AGNSS] state=%d time=%s", (int)m, t);
    if (m != CM_AGNSS_UPDATE_VALID) return 0;

    if (age_s)
    {
        uint32_t dl  = parse_agnss_time(t);
        uint32_t now = (uint32_t)cm_rtc_get_current_time();
        if (dl != 0 && now > LOC_AGNSS_RTC_VALID && now >= dl)
            *age_s = now - dl;             /* 能算出真实年龄 */
        /* 否则保持 0xFFFFFFFF：年龄不可知，交由上层"只要有效就复用"兜底 */
    }
    return 1;
}

/* 执行一次下载，成功(数据有效)返回 true */
static bool agnss_download_once(void)
{
    s_last_valid = 0;
    /* 清掉上一轮超时后迟到回调可能留下的陈旧信号，避免本轮误判 */
    while (s_done && osSemaphoreAcquire(s_done, 0) == osOK) { }

    /* 触发下载(与 modem 查询共用底层通道，加锁)。返回 1=已触发 0=忙 -1=失败 */
    loc_at_lock();
    int r = cm_agnss_data_start_update(agnss_update_cb);
    loc_at_unlock();
    loc_dbg_printf("[AGNSS] start_update ret=%d", r);

    /* 只有 r==1 才真正触发了下载、保证有回调；0(忙)/负(失败) 都直接重试，不空等 */
    if (r != 1) return false;

    if (s_done && osSemaphoreAcquire(s_done, LOC_AGNSS_WAIT_S * TICKS_PER_S) == osOK)
        return (s_last_valid == 1);
    loc_dbg_printf("[AGNSS] wait cb timeout");
    return false;
}

static void sleep_s(uint32_t s)
{
    /* 经 PM 门：P0 等价原 1s 分片总睡 s 秒；休眠期 park 到回 P0(不再周期醒来)。 */
    loc_pm_pace_bg(PM_T_AGNSS, s);
}

/****************************************************************************
 * 主任务
 ****************************************************************************/
static void loc_agnss_task(void *arg)
{
    (void)arg;

    if (!loc_net_wait_ready(120))
        loc_dbg_printf("[AGNSS] net not ready, try anyway");

    /* 参考坐标不再在此硬编码注入：改由服务器 LBS 解析后经 seed 命令下发，
       loc_mqtt.c 调 loc_agnss_inject_refloc()。见文件头说明。 */

    while (1)
    {
        uint8_t cache_min = loc_cfg_get_agnss_cache();   /* 可被远程实时修改 */

        /* 缓存时长=0 -> 关闭 AGNSS：不下载、不耗流量，定期回看开关是否被打开 */
        if (cache_min == 0)
        {
            s_data_valid = 0;                /* 关闭 AGNSS：对外标记为"未用星历" */
            loc_dbg_printf("[AGNSS] disabled (cache=0)");
            sleep_s(LOC_AGNSS_RECHECK_S);
            continue;
        }

        uint32_t age   = 0xFFFFFFFFu;
        int      valid = agnss_query(&age);
        s_data_valid   = valid;             /* 更新对外缓存(供定位包 ag) */
        uint32_t cache_s = (uint32_t)cache_min * 60;
        bool     age_unknown = (age == 0xFFFFFFFFu);

        /*
         * 复用条件：模组数据有效 且【未超出缓存窗口 或 年龄不可知】。
         * 年龄不可知(未校时/解析失败)时，仅凭"有效"即复用——模组自身 120min
         * 有效期是硬兜底，过期后 valid 会变 0，自然触发下载。
         */
        if (valid && (age_unknown || age <= cache_s))
        {
            uint32_t left = age_unknown ? (uint32_t)LOC_AGNSS_RECHECK_S
                                        : (cache_s > age ? cache_s - age : 0);
            if (left == 0 || left > LOC_AGNSS_RECHECK_S) left = LOC_AGNSS_RECHECK_S;
            loc_dbg_printf("[AGNSS] reuse (age=%us cache=%us), recheck in %us",
                           (unsigned int)age, (unsigned int)cache_s, (unsigned int)left);
            sleep_s(left);
            continue;
        }

        /* 需要下载：无效 / 已超出缓存窗口 */
        bool ok = agnss_download_once();
        if (ok)
        {
            s_data_valid = 1;               /* 下载成功 -> 数据有效 */
            /* 本工程先 open GNSS 再下载星历（与官方"先下载后开"建议相反），新下载的星历
               需重启接收机才能被正在运行的引擎采用。仅在尚未定位(fix<2)时热启动一次
               (rst_mode=2 保留并使用新星历)加速首次定位；已定位则不打扰。 */
            cm_gnss_location_info_t gi = {0};
            loc_at_lock();
            int got = (cm_gnss_get_location_info(&gi) == 0);
            if (!got || gi.fix < 2)
            {
                int rr = cm_gnss_reset(2);   /* 热启动 */
                loc_dbg_printf("[AGNSS] hot-reset to apply ephemeris ret=%d", rr);
            }
            loc_at_unlock();
        }
        loc_dbg_printf("[AGNSS] download %s", ok ? "ok" : "fail/timeout");
        sleep_s(ok ? (uint32_t)LOC_AGNSS_RECHECK_S : (uint32_t)LOC_AGNSS_RETRY_S);
    }
}

/* 诊断:实时查询模组辅助数据(星历)状态。
   *mode 写入 cm_agnss_update_result_e(0=无效/2=空,1=有效);*size 写入辅助数据大小。
   返回 cm_agnss_state_query 的返回码(0=查询本身成功)。供 gpsdiag 远程诊断"到底有没有星历"。
   注意:内部自带 loc_at 锁,勿在已持锁区内调用。 */
int loc_agnss_state(int *mode, uint32_t *size)
{
    cm_agnss_update_result_e m = CM_AGNSS_UPDATE_INVALID;
    char     t[24] = {0};
    uint32_t sz    = 0;
    loc_at_lock();
    int qret = cm_agnss_state_query(&m, t, 14, &sz);
    loc_at_unlock();
    if (mode) *mode = (int)m;
    if (size) *size = sz;
    return qret;
}

int loc_agnss_data_valid(void)
{
    return s_data_valid ? 1 : 0;
}

/*
 * 注入服务器 LBS 解析出的粗略参考坐标(WGS-84)，加速首次定位。
 * 仅在尚未定位(fix<2)时注入——不用几百米~千米级的粗坐标覆盖已有真实定位；
 * mode=2 让模组在真定位后自动把参考点更新为精确值。注入成功且仍无定位时热启动
 * 一次(rst=2 保留星历)以尽快采用新参考点。全程持 loc_at 锁，与其它 GNSS/AT 访问串行。
 */
int loc_agnss_inject_refloc(float lat, float lon)
{
    /* 合法性：范围内且非 (0,0)。种子容差达数十公里，无需高精度，只需挡掉明显非法值。 */
    if (lat < -90.0f || lat > 90.0f || lon < -180.0f || lon > 180.0f)
    {
        loc_dbg_printf("[AGNSS] refloc reject out-of-range %.4f,%.4f", lat, lon);
        return 0;
    }
    if (lat > -0.01f && lat < 0.01f && lon > -0.01f && lon < 0.01f)
    {
        loc_dbg_printf("[AGNSS] refloc reject null-island");
        return 0;
    }

    int applied = 0;
    loc_at_lock();

    cm_gnss_location_info_t gi = {0};
    int got = (cm_gnss_get_location_info(&gi) == 0);
    if (got && gi.fix >= 2)
    {
        loc_dbg_printf("[AGNSS] refloc skip (already fix=%d)", gi.fix);   /* 别覆盖真实定位 */
    }
    else
    {
        cm_agnss_location_t ref = { .latitude = lat, .longitude = lon, .mode = 2 };
        int rr = cm_gnss_config(CM_GNSS_CONFIG_TYPE_AGNSS_LOCATION, &ref);
        loc_dbg_printf("[AGNSS] inject refloc %.4f,%.4f ret=%d", lat, lon, rr);
        if (rr == 0)
        {
            applied = 1;
            /* 引擎已在运行，注入的参考点需热启动才会被本轮采集采用(与星历下载同理) */
            int hr = cm_gnss_reset(2);
            loc_dbg_printf("[AGNSS] hot-reset to apply refloc ret=%d", hr);
        }
    }

    loc_at_unlock();
    return applied;
}

/****************************************************************************
 * Public Functions
 ****************************************************************************/
void loc_agnss_start(void)
{
    if (s_done == NULL)
        s_done = osSemaphoreNew(1, 0, NULL);

    osThreadAttr_t attr = {0};
    attr.name       = "agnss";
    attr.stack_size = 4 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_agnss_task, NULL, &attr);
}
