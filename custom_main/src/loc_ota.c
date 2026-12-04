/**
 * @file    loc_ota.c
 * @brief   OTA：升级前 HTTP 可达性探测 + cm_ota 自下载升级（走 cm_httpclient，可控可观测）
 *
 * 背景：cm_fota(最小系统方案)的下载是模组黑盒，在本设备上一直报 855(下载失败)，而
 * cm_httpclient 实测可下(urltest 拿到 206)。故 OTA 改用 cm_ota 方案：APP 自己用
 * cm_httpclient 分块下载升级包 -> cm_ota_firmware_write 写入 -> cm_ota_upgrade 触发升级，
 * 全程通过 MQTT(cmd/ack)上报 stage/进度/错误，便于远程排查。参考官方 cm_fota_demo。
 *
 * 升级包：APP整包(Windows fbfmake) 或 全系统差分(adiff -p)，均为 cm_ota 兼容的 system_patch.bin。
 * 下载在独立 worker 线程里做(分钟级)，不阻塞 MQTT 主任务。
 */
#include <string.h>
#include <stdio.h>

#include "cm_os.h"
#include "cm_http.h"
#include "cm_ota.h"
#include "cm_mem.h"

#include "loc_ota.h"
#include "loc_dbg.h"
#include "loc_mqtt.h"
#include "loc_id.h"

/* HTTP 客户端使用的 PDP 上下文索引。0 = 默认（与官方 demo 一致，urltest 已验证可用）。 */
#define LOC_OTA_HTTP_CID   0
#define LOC_OTA_CONN_TMO   10           /* 连接超时(s) */
#define LOC_OTA_RSP_TMO    10           /* 响应超时(s) */
#define LOC_OTA_CHUNK      (8 * 1024)   /* 分块下载大小(字节) */

/****************************************************************************
 * URL 拆分
 ****************************************************************************/
/* 从 "http(s)://host[:port]/path" 拆出 host("http://host:port") 与 path("/path")。
   无端口时按协议补默认端口(80/443)。返回 0 成功、-1 失败。 */
static int url_split(const char *url, char *host, int hostsz, char *path, int pathsz)
{
    const char *p;
    int is_https = 0;
    if (strncmp(url, "http://", 7) == 0)       p = url + 7;
    else if (strncmp(url, "https://", 8) == 0) { p = url + 8; is_https = 1; }
    else return -1;

    const char *slash = strchr(p, '/');
    if (slash == NULL) return -1;

    int hlen = (int)(slash - url);
    if (hlen <= 0 || hlen >= hostsz) return -1;
    memcpy(host, url, hlen);
    host[hlen] = '\0';

    const char *colon = strchr(p, ':');
    int has_port = (colon != NULL && colon < slash);
    if (!has_port)
    {
        int n = snprintf(host + hlen, hostsz - hlen, ":%d", is_https ? 443 : 80);
        if (n <= 0 || hlen + n >= hostsz) return -1;
    }

    int plen = (int)strlen(slash);
    if (plen >= pathsz) return -1;
    memcpy(path, slash, plen);
    path[plen] = '\0';
    return 0;
}

/****************************************************************************
 * 可达性探测（Range 0-9，只取 10 字节）
 ****************************************************************************/
int loc_ota_http_probe(const char *url, int *out_code, int *out_rc, char *err, int errsz)
{
    if (out_code) *out_code = 0;
    if (out_rc)   *out_rc   = -1;
    if (err && errsz) err[0] = '\0';

    if (url == NULL || url[0] == '\0') { if (err) snprintf(err, errsz, "empty url"); return -1; }

    int is_https = (strncmp(url, "https://", 8) == 0);
    char host[160] = {0}, path[208] = {0};
    if (url_split(url, host, sizeof(host), path, sizeof(path)) != 0) { if (err) snprintf(err, errsz, "bad url"); return -1; }

    cm_httpclient_handle_t cli = NULL;
    cm_httpclient_ret_code_e rc = cm_httpclient_create((const uint8_t *)host, NULL, &cli);
    if (rc != CM_HTTP_RET_CODE_OK || cli == NULL)
    {
        if (out_rc) *out_rc = (int)rc;
        if (err) snprintf(err, errsz, "create fail");
        return -2;
    }

    cm_httpclient_cfg_t cfg = {0};
    cfg.ssl_enable = is_https ? 1 : 0;
    cfg.ssl_id = 0;
    cfg.cid = LOC_OTA_HTTP_CID;
    cfg.conn_timeout = LOC_OTA_CONN_TMO;
    cfg.rsp_timeout = LOC_OTA_RSP_TMO;
    cfg.dns_priority = 1;
    cm_httpclient_set_cfg(cli, cfg);

    char header[24];
    int hn = snprintf(header, sizeof(header), "Range:bytes=0-9\r\n");
    cm_httpclient_custom_header_set(cli, (uint8_t *)header, (uint16_t)hn);

    cm_httpclient_sync_response_t rsp = {0};
    cm_httpclient_sync_param_t param = { HTTPCLIENT_REQUEST_GET, (const uint8_t *)path, 0, NULL };
    rc = cm_httpclient_sync_request(cli, param, &rsp);

    int ret;
    if (rc != CM_HTTP_RET_CODE_OK)
    {
        if (out_rc) *out_rc = (int)rc;
        const char *why = "http fail";
        switch (rc)
        {
            case CM_HTTP_RET_CODE_CONNECT_FAIL:   why = "connect fail"; break;
            case CM_HTTP_RET_CODE_URL_PARSE_FAIL: why = "url parse";    break;
            case CM_HTTP_RET_CODE_SEND_DATA_FAIL: why = "send fail";    break;
            case CM_HTTP_RET_CODE_CLIENT_IS_BUSY: why = "busy";         break;
            case CM_HTTP_RET_CODE_MALLOC_FAIL:    why = "no mem";       break;
            default: break;
        }
        if (err) snprintf(err, errsz, "%s", why);
        ret = -3;
    }
    else
    {
        if (out_code) *out_code = (int)rsp.response_code;
        if (rsp.response_code == 200 || rsp.response_code == 206) ret = 0;
        else { if (err) snprintf(err, errsz, "http %u", (unsigned)rsp.response_code); ret = -4; }
    }

    cm_httpclient_custom_header_free(cli);
    cm_httpclient_sync_free_data(cli);
    cm_httpclient_terminate(cli);
    cm_httpclient_delete(cli);
    return ret;
}

/****************************************************************************
 * cm_ota 自下载升级 worker
 ****************************************************************************/
static osSemaphoreId_t s_ota_req  = NULL;   /* 请求信号(命令->worker) */
static osMutexId_t     s_ota_mtx  = NULL;   /* 保护 url 缓冲 */
static volatile int    s_ota_busy = 0;
static char            s_ota_url[257] = {0};

/* 上报一条 OTA 状态到 cmd/ack：{"cmd":"ota"<frag>}，frag 以逗号开头(如 ,"stage":"dl","pct":50) */
static void ota_report(const char *frag)
{
    if (!loc_mqtt_is_connected()) return;
    char p[192];
    int n = snprintf(p, sizeof(p), "{\"cmd\":\"ota\"%s}", frag ? frag : "");
    if (n > 0 && n < (int)sizeof(p))
        loc_mqtt_publish(loc_id_topic_ack(), p, n, 0);
    loc_dbg_printf("[OTA] %s", frag ? frag : "");
}

/* 一次 HTTP Range 请求（复用调用方传入的【常驻】client；其 create/set_cfg/terminate/delete
   由调用方统一管理，避免每块新建/删除——cm_httpclient 全局实例上限只有 4 个且 delete 为异步）。
   getsize=1：只取文件总大小写入 *filelen；否则取 [start,end] 到 buf 写入 *datalen。
   返回 0 成功、<0 失败。 */
static int http_range(cm_httpclient_handle_t cli, const char *path,
                      uint8_t *buf, uint32_t bufsz,
                      uint32_t start, uint32_t end, int getsize,
                      uint32_t *filelen, uint32_t *datalen)
{
    char hdr[48];
    if (getsize) snprintf(hdr, sizeof(hdr), "Range:bytes=0-9\r\n");
    else         snprintf(hdr, sizeof(hdr), "Range:bytes=%u-%u\r\n", (unsigned)start, (unsigned)end);
    cm_httpclient_custom_header_set(cli, (uint8_t *)hdr, (uint16_t)strlen(hdr));

    cm_httpclient_sync_response_t rsp = {0};
    cm_httpclient_sync_param_t param = { HTTPCLIENT_REQUEST_GET, (const uint8_t *)path, 0, NULL };
    cm_httpclient_ret_code_e rc = cm_httpclient_sync_request(cli, param, &rsp);

    int ret = 0;
    if (rc != CM_HTTP_RET_CODE_OK || (rsp.response_code != 200 && rsp.response_code != 206))
    {
        ret = -1;
    }
    else if (getsize)
    {
        const char *cr = rsp.response_header ? strstr((const char *)rsp.response_header, "Content-Range") : NULL;
        int total = 0;
        if (cr && sscanf(cr, "%*[^/]/%d", &total) == 1 && total > 0) { if (filelen) *filelen = (uint32_t)total; }
        else ret = -2;
    }
    else
    {
        if (rsp.response_content != NULL && rsp.response_content_len > 0 && rsp.response_content_len <= bufsz)
        {
            memcpy(buf, rsp.response_content, rsp.response_content_len);
            if (datalen) *datalen = rsp.response_content_len;
        }
        else ret = -3;
    }

    /* 每次请求后清理响应数据与自定义头，供同一 client 下次请求复用（不 terminate/delete） */
    cm_httpclient_custom_header_free(cli);
    cm_httpclient_sync_free_data(cli);
    return ret;
}

/* 执行一次完整 OTA：探测 -> init/erase -> 取大小 -> 分块下载写入 -> 触发升级。全程上报。 */
static void ota_do_upgrade(const char *url)
{
    ota_report(",\"stage\":\"begin\"");

    int is_https = (strncmp(url, "https://", 8) == 0);
    char host[160] = {0}, path[208] = {0};
    if (url_split(url, host, sizeof(host), path, sizeof(path)) != 0)
    { ota_report(",\"ok\":false,\"err\":\"bad url\""); return; }

    /* 1) 可达性探测：连不上就早退，给出清晰原因 */
    {
        int c = 0, rc = -1; char w[40] = {0};
        if (loc_ota_http_probe(url, &c, &rc, w, sizeof(w)) != 0)
        {
            char e[100];
            snprintf(e, sizeof(e), ",\"stage\":\"probe\",\"ok\":false,\"code\":%d,\"rc\":%d,\"why\":\"%s\"", c, rc, w);
            ota_report(e);
            return;
        }
    }

    /* 2) cm_ota 初始化 + 擦除升级区 */
    if (cm_ota_init() < 0)           { ota_report(",\"ok\":false,\"err\":\"ota_init\""); return; }
    if (cm_ota_firmware_erase() < 0) { ota_report(",\"ok\":false,\"err\":\"erase\"");    return; }

    /* 2.5) 建立【常驻】HTTP client：整个下载(取大小 + 所有分块)复用同一句柄，末尾统一释放。
            避免逐块 create/delete——cm_httpclient 全局实例上限 HTTPCLIENT_CTX_MAX_NUM=4，且
            delete 为异步(投递 eloop、建议连续调用间隔 100ms)，逐块新建易耗尽实例返回 651 使
            OTA 中止；HTTPS 逐块还会重复 TLS 握手，低效。 */
    cm_httpclient_handle_t cli = NULL;
    if (cm_httpclient_create((const uint8_t *)host, NULL, &cli) != CM_HTTP_RET_CODE_OK || cli == NULL)
    { ota_report(",\"ok\":false,\"err\":\"http_create\""); return; }

    {
        cm_httpclient_cfg_t cfg = {0};
        cfg.ssl_enable   = is_https ? 1 : 0;
        cfg.ssl_id       = 0;
        cfg.cid          = LOC_OTA_HTTP_CID;
        cfg.conn_timeout = LOC_OTA_CONN_TMO;
        cfg.rsp_timeout  = LOC_OTA_RSP_TMO;
        cfg.dns_priority = 1;
        cm_httpclient_set_cfg(cli, cfg);
    }

    uint8_t *buf = NULL;

    /* 3) 取升级包总大小 */
    uint32_t filelen = 0, datalen = 0;
    if (http_range(cli, path, NULL, 0, 0, 0, 1, &filelen, &datalen) != 0 || filelen == 0)
    { ota_report(",\"ok\":false,\"err\":\"getsize\""); goto cleanup; }

    /* 4) 上报升级区容量与所需大小（仅上报，不硬拦截——真不够时 cm_ota_firmware_write 会失败并被捕获，
          避免因 get_capacity 语义不确定而误判 nospace） */
    {
        int cap = cm_ota_get_capacity();
        char s[72];
        snprintf(s, sizeof(s), ",\"stage\":\"cap\",\"cap\":%d,\"need\":%u", cap, (unsigned)filelen);
        ota_report(s);
    }

    cm_ota_set_otasize((int)filelen);
    { char s[64]; snprintf(s, sizeof(s), ",\"stage\":\"dl\",\"total\":%u", (unsigned)filelen); ota_report(s); }

    /* 5) 分块下载 + 写入 */
    buf = (uint8_t *)cm_malloc(LOC_OTA_CHUNK + 1024);
    if (!buf) { ota_report(",\"ok\":false,\"err\":\"nomem\""); goto cleanup; }

    {
        uint32_t off = 0;
        int last_pct = -1, ok = 1;
        while (off < filelen)
        {
            uint32_t end = off + LOC_OTA_CHUNK - 1;
            if (end >= filelen) end = filelen - 1;

            datalen = 0;
            if (http_range(cli, path, buf, LOC_OTA_CHUNK + 1024, off, end, 0, &filelen, &datalen) != 0 || datalen == 0)
            { char e[64]; snprintf(e, sizeof(e), ",\"ok\":false,\"err\":\"dl\",\"at\":%u", (unsigned)off); ota_report(e); ok = 0; break; }

            /* 顺序追加写：失败即中止，不原地重试——firmware_write 依赖内部游标，若首调已部分推进游标
               再重写同块会破坏累加；下方 get_written_size != filelen 的完整性校验会兜底 erase。 */
            if (cm_ota_firmware_write((const char *)buf, datalen) != 0)
            { char e[64]; snprintf(e, sizeof(e), ",\"ok\":false,\"err\":\"write\",\"at\":%u", (unsigned)off); ota_report(e); ok = 0; break; }

            off += datalen;
            int pct = (int)((uint64_t)off * 100 / filelen);   /* 64位中间量，防大包(>~42MB) off*100 溢出 uint32 */
            if (pct >= last_pct + 10 || off >= filelen)
            { last_pct = pct; char s[48]; snprintf(s, sizeof(s), ",\"stage\":\"dl\",\"pct\":%d", pct); ota_report(s); }

            osDelay(10 / 5);   /* 让出片刻，给协议栈/MQTT 喘息(仿 demo) */
        }
        cm_free(buf);
        buf = NULL;

        if (!ok) { cm_ota_firmware_erase(); goto cleanup; }
    }

    /* 6) 校验写入完整 */
    {
        int wsize = cm_ota_get_written_size();
        if (wsize != (int)filelen)
        {
            char e[72];
            snprintf(e, sizeof(e), ",\"ok\":false,\"err\":\"incomplete\",\"w\":%d,\"t\":%u", wsize, (unsigned)filelen);
            ota_report(e);
            cm_ota_firmware_erase();
            goto cleanup;
        }
    }

    /* 7) 触发升级(校验+重启) */
    ota_report(",\"stage\":\"upgrade\"");
    {
        int u = cm_ota_upgrade();
        if (u < 0)
        {
            char e[48];
            snprintf(e, sizeof(e), ",\"ok\":false,\"err\":\"upgrade %d\"", u);
            ota_report(e);
            cm_ota_firmware_erase();
            goto cleanup;
        }
    }
    ota_report(",\"stage\":\"rebooting\",\"ok\":true");
    /* 模组随后重启进入新固件；telemetry 会上报新版本号 */

cleanup:
    if (buf) cm_free(buf);
    cm_httpclient_terminate(cli);
    cm_httpclient_delete(cli);
}

static void ota_worker(void *arg)
{
    (void)arg;
    while (1)
    {
        if (s_ota_req) osSemaphoreAcquire(s_ota_req, osWaitForever);
        s_ota_busy = 1;

        char url[257];
        if (s_ota_mtx) osMutexAcquire(s_ota_mtx, osWaitForever);
        strncpy(url, s_ota_url, sizeof(url) - 1);
        url[sizeof(url) - 1] = '\0';
        if (s_ota_mtx) osMutexRelease(s_ota_mtx);

        ota_do_upgrade(url);

        s_ota_busy = 0;
    }
}

/****************************************************************************
 * Public
 ****************************************************************************/
int loc_ota_request(const char *url)
{
    if (s_ota_busy) return -1;               /* 正在升级，拒绝并发 */
    if (!url || !url[0]) return -1;
    if (s_ota_mtx) osMutexAcquire(s_ota_mtx, osWaitForever);
    strncpy(s_ota_url, url, sizeof(s_ota_url) - 1);
    s_ota_url[sizeof(s_ota_url) - 1] = '\0';
    if (s_ota_mtx) osMutexRelease(s_ota_mtx);
    if (s_ota_req) osSemaphoreRelease(s_ota_req);
    return 0;
}

void loc_ota_start(void)
{
    if (s_ota_req == NULL) s_ota_req = osSemaphoreNew(1, 0, NULL);
    if (s_ota_mtx == NULL) s_ota_mtx = osMutexNew(NULL);

    osThreadAttr_t attr = {0};
    attr.name       = "otaw";
    attr.stack_size = 8 * 1024;
    attr.priority   = osPriorityNormal;
    osThreadNew((osThreadFunc_t)ota_worker, NULL, &attr);
}
