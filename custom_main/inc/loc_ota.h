/**
 * @file    loc_ota.h
 * @brief   OTA 辅助：升级前 HTTP 可达性探测
 *
 * cm_fota（最小系统方案）内部的下载是黑盒——失败只回一个笼统的 855(CM_FOTA_CMIOT_ERROR_DOWNLOAD)，
 * 看不出是"连不上/DNS/超时/文件不存在"。本模块仿官方 cm_fota_demo 的"预下载校验"，用模组自身的
 * HTTP 栈对升级 URL 发一个 Range: bytes=0-9 的 GET（只取前 10 字节），把结果变成可读原因，
 * 供 OTA 前做闸门 + 通过 MQTT 上报排查（尤其定向卡这类"只通 broker 端口"的场景）。
 */
#ifndef __LOC_OTA_H__
#define __LOC_OTA_H__

/*
 * 探测 url 是否可下载（与 cm_fota 走同一条模组数据路径）。
 * 返回：0 = 可达且文件可下(HTTP 200/206)；<0 = 不可达/异常。
 * 出参（均可传 NULL）：
 *   out_code : HTTP 响应码（拿到响应才有，否则 0）
 *   out_rc   : cm_httpclient 返回码（cm_httpclient_ret_code_e，如 656=连接失败）
 *   err/errsz: 一段可读原因，如 "connect fail" / "http 404" / "bad url"
 */
int loc_ota_http_probe(const char *url, int *out_code, int *out_rc, char *err, int errsz);

/* 启动 OTA 工作线程（非阻塞，开机调用一次）。线程空转等待请求。 */
void loc_ota_start(void);

/* 请求一次 cm_ota 自下载升级：把 url 交给 worker，立即返回。
   worker 会：探测可达 -> cm_ota 初始化/擦除 -> cm_httpclient 分块下载并写入 -> cm_ota_upgrade，
   全程把 stage/进度/错误上报到 cmd/ack。
   返回：0 已受理；-1 正忙(已有升级在跑)或参数非法。 */
int loc_ota_request(const char *url);

#endif /* __LOC_OTA_H__ */
