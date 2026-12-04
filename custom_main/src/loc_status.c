/**
 * @file    loc_status.c
 * @brief   设备硬件状态周期上报：电量/信号/网络信息 -> dev/<id>/status
 *
 * 采集项与 loc_diag 的串口诊断一致（电压/RSRP/RSSI 等），另增运营商/制式/注册态/
 * 小区/IP/APN/IMEI/ICCID，组装成一条 JSON 通过共享 MQTT 连接发布。
 * 信号换算沿用 loc_diag 已验证公式：rsrp_dbm=raw-140，rssi_dbm=raw-111。
 */
#include <stdint.h>
#include <stdbool.h>
#include <string.h>
#include <stdio.h>
#include <stdlib.h>

#include "cm_os.h"
#include "cm_rtc.h"
#include "cm_sys.h"
#include "cm_sim.h"
#include "cm_adc.h"
#include "cm_modem.h"
#include "cm_modem_info.h"
#include "cm_virt_at.h"

#include "loc_status.h"
#include "loc_mqtt.h"
#include "loc_id.h"
#include "loc_cfg.h"
#include "loc_ntp.h"
#include "loc_dbg.h"
#include "loc_at.h"
#include "loc_pm.h"
#include "app_version.h"

/* 取 AT 响应里第 idx 个双引号包裹的子串(0基)，写入 out。成功返回 1。 */
static int at_get_quoted(const char *s, int idx, char *out, int outsz)
{
    int cnt = 0;
    const char *p = s;
    while ((p = strchr(p, '"')) != NULL)
    {
        const char *start = p + 1;
        const char *end = strchr(start, '"');
        if (!end) break;
        if (cnt == idx)
        {
            int n = (int)(end - start);
            if (n > outsz - 1) n = outsz - 1;
            memcpy(out, start, n);
            out[n] = '\0';
            return 1;
        }
        cnt++;
        p = end + 1;
    }
    out[0] = '\0';
    return 0;
}

/* 发一条 AT，把响应放入 buf(会补 '\0')。返回 0 成功。
   SDK 同步接口最多向 rsp 写 1024 字节（cm_virt_at.h：rsp_len 为纯输出参数、不感知
   调用方缓冲大小），故接收缓冲必须 >=1025，否则 AT+CGDCONT? 等长响应会越界写栈。
   at_query 仅由 get_ip/get_apn/get_msisdn 在 loc_status_report_once 的 loc_at_lock
   持锁区内、单一 loc_status 任务中调用，static 缓冲独占、无并发风险。 */
static int at_query(const char *cmd, char *buf, int bufsz)
{
    static uint8_t rsp[1024 + 1];
    int32_t  rl  = 0;   /* 纯输出参数，初值对 SDK 无意义 */
    int32_t  ret = cm_virt_at_send_sync((const uint8_t *)cmd, rsp, &rl, 5);
    if (ret < 0) { buf[0] = '\0'; return -1; }
    if (rl < 0) rl = 0;
    if (rl > (int32_t)sizeof(rsp) - 1) rl = (int32_t)sizeof(rsp) - 1;
    rsp[rl] = '\0';
    int n = (int)strlen((char *)rsp);
    if (n > bufsz - 1) n = bufsz - 1;
    memcpy(buf, rsp, n);
    buf[n] = '\0';
    return 0;
}

/* 查询本机 IP（AT+CGPADDR=1 -> +CGPADDR: 1,"10.x.x.x"） */
static void get_ip(char *out, int outsz)
{
    char rsp[256];
    out[0] = '\0';
    if (at_query("AT+CGPADDR=1\r\n", rsp, sizeof(rsp)) == 0)
        at_get_quoted(rsp, 0, out, outsz);
}

/* 查询生效 APN（AT+CGDCONT? -> +CGDCONT: 1,"IPV4V6","internet",...，APN 为第 2 个引号串） */
static void get_apn(char *out, int outsz)
{
    char rsp[256];
    out[0] = '\0';
    if (at_query("AT+CGDCONT?\r\n", rsp, sizeof(rsp)) == 0)
        at_get_quoted(rsp, 1, out, outsz);
}

/* 是否像合法号码：可选前导 '+'，其余全为数字，且数字位数 >=5 */
static int is_phone(const char *s)
{
    int n = 0;
    if (*s == '+') s++;
    for (; *s; s++)
    {
        if (*s < '0' || *s > '9') return 0;   /* 含非数字(如乱码 "0418F22A")直接判废 */
        n++;
    }
    return n >= 5;
}

/* 是否像合法 IP：含 '.'(IPv4) 或 ':'(IPv6) 且长度足够。可排除 "418E"/iccid 之类坏读 */
static int is_ip(const char *s)
{
    return (strchr(s, '.') != NULL || strchr(s, ':') != NULL) && (int)strlen(s) >= 7;
}

/* 查询本机号码（AT+CNUM -> +CNUM: <alpha>,"<number>",<type>）。
   alpha 可能为空引号串，故遍历各引号串，取首个“全数字”的号码。
   国内多数卡未写号码，查不到则留空。 */
static void get_msisdn(char *out, int outsz)
{
    char rsp[256], tok[32];
    out[0] = '\0';
    if (at_query("AT+CNUM\r\n", rsp, sizeof(rsp)) != 0) return;
    for (int i = 0; i < 4; i++)
    {
        if (!at_get_quoted(rsp, i, tok, sizeof(tok))) break;
        if (is_phone(tok))
        {
            strncpy(out, tok, outsz - 1);
            out[outsz - 1] = '\0';
            return;
        }
    }
}

/* 全数字且长度在 [lo,hi] */
static int digits_len_ok(const char *s, int lo, int hi)
{
    int n = 0;
    for (; s[n]; n++) if (s[n] < '0' || s[n] > '9') return 0;
    return n >= lo && n <= hi;
}

/* ICCID：19-20 位、以 89(电信行业前缀)开头，允许十六进制字母。
   不能按纯数字校验——中移物联卡等存在中间带字母的卡号
   （例如 8986xxxxxxxxDxxxxxxx 这类第 13 位为字母的卡号）。 */
static int iccid_ok(const char *s)
{
    int n = (int)strlen(s);
    if (n < 19 || n > 20) return 0;
    if (s[0] != '8' || s[1] != '9') return 0;
    for (int i = 0; i < n; i++)
    {
        char c = s[i];
        if (!((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')))
            return 0;
    }
    return 1;
}

static void loc_status_report_once(void)
{
    if (!loc_mqtt_is_connected()) return;

    /* 设备静态标识（IMEI=设备；ICCID/IMSI=SIM 卡）。开机时 SIM 可能尚未就绪导致读到
       空/坏值，故放入周期循环并在 AT 锁内重读+校验：全部取得合法值后 g_id_ready 置位、
       不再重读；无 SIM 时 iccid/imsi 保持空、每轮低开销重试直到插卡。 */
    static char g_imei[16] = {0}, g_iccid[21] = {0}, g_imsi[16] = {0};
    static int  g_id_ready = 0;

    /*
     * 易受瞬时坏读影响的字段(运营商/CSQ/SIM/IP/APN/号码)采用"校验+保留上次正确值"：
     * 模组在网络/SIM 短暂抖动时，这些查询会偶发返回空/乱码(如 sim=false、ip 串成
     * iccid、msisdn 乱码)。本函数单任务调用，故用 static 缓存上次有效值，坏读时沿用，
     * 保证发出的遥测始终是“最近一次可信值”，不再出现垃圾。
     */
    static char g_oper[20] = {0}, g_ip[48] = {0}, g_apn[40] = {0}, g_msisdn[24] = {0};
    static int  g_rat = 0, g_csq = 99, g_sim = 1, g_sim_fail = 0;

    uint32_t now = (uint32_t)cm_rtc_get_current_time();

    /* 运行时长(秒)：用内核单调滴答计算，不受 NTP 校时导致的 RTC 跳变影响。
       约 200Hz 下 uint32 滴答 ~248 天回绕，IoT 场景可接受。 */
    uint32_t freq    = osKernelGetTickFreq();
    uint32_t uptime  = freq ? (osKernelGetTickCount() / freq) : 0;

    /* 电量(mV) */
    uint32_t vbat = 0;
    cm_adc_vbat_read(&vbat);

    /* ↓↓↓ 整批 modem/AT/SIM 查询加锁串行化，避免与 net/diag 任务争用底层 AT 通道
           （这是 sim=false / ip 串成 iccid / msisdn 乱码等坏读的根因）。
           锁内不做 osDelay / 不发 MQTT / 不打印，保证持锁时间短。 */
    loc_at_lock();

    /* 设备静态标识重读（锁内，仅在尚未取齐合法值时执行）。重读前对临时缓冲清零，
       避免上次较长坏读的残留字节污染本次较短的合法值。 */
    if (!g_id_ready)
    {
        char t_imei[16] = {0}, t_iccid[21] = {0}, t_imsi[16] = {0};
        int ok_i = (cm_sys_get_imei(t_imei)   == 0 && digits_len_ok(t_imei, 15, 15));
        int ok_c = (loc_at_read_iccid(t_iccid, sizeof(t_iccid)) == 0 && iccid_ok(t_iccid));
        int ok_s = (cm_sim_get_imsi(t_imsi)   == 0 && digits_len_ok(t_imsi, 14, 15));
        if (ok_i) { strncpy(g_imei,  t_imei,  sizeof(g_imei)  - 1); g_imei[sizeof(g_imei)   - 1] = '\0'; }
        if (ok_c) { strncpy(g_iccid, t_iccid, sizeof(g_iccid) - 1); g_iccid[sizeof(g_iccid) - 1] = '\0'; }
        if (ok_s) { strncpy(g_imsi,  t_imsi,  sizeof(g_imsi)  - 1); g_imsi[sizeof(g_imsi)   - 1] = '\0'; }
        if (ok_i && ok_c && ok_s) g_id_ready = 1;
    }

    /* CSQ（0-31，99 无效）：仅在有效时刷新缓存 */
    char csq_s[12] = {0}, ber_s[12] = {0};
    if (cm_modem_get_csq(csq_s, ber_s) == 0)
    {
        int c = atoi(csq_s);
        if (c != 99) g_csq = c;
    }

    /* 精细信号：rsrp/rssi dBm（读失败则维持 0，无坏读问题） */
    cm_radio_info_t radio = {0};
    int rsrp = 0, rssi = 0;
    if (cm_modem_info_radio(&radio) == 0)
    {
        rsrp = (int)radio.rsrp - 140;
        rssi = (int)radio.rssi - 111;
    }

    /* 小区：cid/tac/snr（返回值为获取到的小区数，>=1 才有有效数据） */
    cm_cell_info_t cell = {0};
    unsigned int cid = 0; int tac = 0, snr = 0;
    if (cm_modem_info_cell(&cell, 1) >= 1)
    {
        cid = (unsigned int)cell.cid;
        tac = (int)cell.tac;
        snr = (int)(int16_t)cell.snr;
    }

    /* 运营商 + 制式：仅在 oper 非空时刷新(空字符串视为坏读，沿用上次)。
       防御性去引号：某些模组固件的 cm_modem_get_cops 运营商名自带引号(如 "CHN-UNICOM")，
       直接拼进遥测 JSON 会变成 "oper":""..."" 非法 JSON、整条被服务器丢弃 → 面板无信息。
       故去掉运营商名里的所有引号后再存(无引号时为无害空操作)。 */
    cm_cops_info_t cops = {0};
    if (cm_modem_get_cops(&cops) == 0 && cops.oper[0] != '\0')
    {
        char tmp[sizeof(g_oper)];
        size_t j = 0;
        for (size_t i = 0; cops.oper[i] != '\0' && j < sizeof(tmp) - 1; i++)
            if (cops.oper[i] != '"') tmp[j++] = cops.oper[i];
        tmp[j] = '\0';
        if (tmp[0] != '\0')   /* 去引号后仍非空才刷新 */
        {
            strncpy(g_oper, tmp, sizeof(g_oper) - 1);
            g_oper[sizeof(g_oper) - 1] = '\0';
            g_rat = (int)cops.act;
        }
    }

    /* 注册状态 */
    cm_cereg_state_t cereg = {0};
    int reg = 0;
    if (cm_modem_get_cereg_state(&cereg) == 0) reg = (int)cereg.state;

    /* SIM：cpin>=0 表示已识别到卡。去抖——需连续 2 次失败才报 false，过滤瞬时抖动 */
    if (cm_modem_get_cpin() >= 0) { g_sim = 1; g_sim_fail = 0; }
    else if (++g_sim_fail >= 2)   { g_sim = 0; }

    /* IP / APN / 本机号码（虚拟 AT 查询）：仅在格式合法时刷新缓存 */
    char ip[48] = {0}, apn[40] = {0}, msisdn[24] = {0};
    get_ip(ip, sizeof(ip));
    get_apn(apn, sizeof(apn));
    get_msisdn(msisdn, sizeof(msisdn));

    loc_at_unlock();   /* ↑↑↑ 查询结束，释放 AT 锁；以下校验/拼包为纯 CPU 操作 */

    if (is_ip(ip))   { strncpy(g_ip, ip, sizeof(g_ip) - 1);     g_ip[sizeof(g_ip) - 1] = '\0'; }
    if (apn[0])      { strncpy(g_apn, apn, sizeof(g_apn) - 1);  g_apn[sizeof(g_apn) - 1] = '\0'; }
    if (msisdn[0])   { strncpy(g_msisdn, msisdn, sizeof(g_msisdn) - 1); g_msisdn[sizeof(g_msisdn) - 1] = '\0'; }

    /* 当前 GNSS 定位模式：让云端在"无定位"期间也能及时知道，而非沿用上次旧定位 */
    int gf = loc_gnss_fix();
    const char *gfix = (gf >= 3) ? "3d" : (gf == 2) ? "2d" : "none";

    /* online 由独立的 presence 消息表达；本遥测不再带 online。dev 已在 topic 中 */
    char payload[640];
    int len = snprintf(payload, sizeof(payload),
        "{\"ts\":%u,\"fw\":\"%s\",\"build\":\"%s\",\"uptime\":%u,\"vbat\":%u,\"gfix\":\"%s\","
        "\"csq\":%d,\"rsrp\":%d,\"rssi\":%d,\"snr\":%d,"
        "\"oper\":\"%s\",\"rat\":%d,\"reg\":%d,"
        "\"cid\":%u,\"tac\":%d,\"ip\":\"%s\",\"apn\":\"%s\","
        "\"sim\":%s,\"time_ok\":%s,\"imei\":\"%s\",\"iccid\":\"%s\",\"imsi\":\"%s\",\"msisdn\":\"%s\","
        "\"reset\":\"%s\",\"pm\":%d,\"nwk\":%u,\"lpm\":%u}",
        (unsigned int)now, APP_FW_VERSION, APP_FW_BUILD, (unsigned int)uptime, (unsigned int)vbat, gfix,
        g_csq, rsrp, rssi, snr,
        g_oper, g_rat, reg,
        cid, tac, g_ip, g_apn,
        g_sim ? "true" : "false", loc_ntp_time_ok() ? "true" : "false", g_imei, g_iccid, g_imsi, g_msisdn,
        loc_pm_boot_reason(), (int)loc_pm_get_mode(), (unsigned int)loc_pm_next_wake(), (unsigned int)loc_pm_lpm_count());

    if (len <= 0 || len >= (int)sizeof(payload))
    {
        loc_dbg_printf("[STAT] payload build error (%d)", len);
        return;
    }

    if (loc_mqtt_publish(loc_id_topic_telemetry(), payload, len, 0) == 0)
        loc_dbg_printf("[STAT] published %dB", len);
}

static void loc_status_task(void *arg)
{
    (void)arg;

    while (1)
    {
        loc_status_report_once();

        /* 节奏门：P0 等价 osDelay(interval)；休眠期 park，唤醒窗口内放行一轮遥测。
           (原按秒分片是为改间隔快生效，改后远程改间隔最长延迟一个 interval，可接受) */
        loc_pm_wait_window(PM_T_STAT, loc_cfg_get_status_interval());
    }
}

void loc_status_start(void)
{
    osThreadAttr_t attr = {0};
    attr.name       = "stat";
    attr.stack_size = 6 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)loc_status_task, NULL, &attr);
}
