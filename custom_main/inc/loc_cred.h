/**
 * @file    loc_cred.h
 * @brief   一机一密 MQTT 凭据推导（与云端 auth.DeviceMQTTPassword 完全一致）
 *
 * 方案：
 *   username = "<SN>|<IMEI>"
 *   password = Base64URL( HMAC-SHA256( LOC_DEVICE_SECRET, "v1|<SN>|<IMEI>" ) )[:32]
 *
 * 设备开机自算，出厂无需逐台写密码；服务端 /mqtt/auth 用同一算法重算比对。
 * 必须把 LOC_DEVICE_SECRET 改成与服务端 DEVICE_SECRET 相同的私钥（切勿用默认值上线）。
 *
 * 注意：本文件为纯软件推导，随固件编译；本机无嵌入式工具链，未做编译验证，
 * 烧录前请在 SDK 工程内编译确认。
 */
#ifndef LOC_CRED_H
#define LOC_CRED_H

/* 部署配置（MQTT 服务器、账号、一机一密私钥）放在本地文件 loc_secrets.h，不入库。 */
#if defined(__has_include)
#  if !__has_include("loc_secrets.h")
#    error "缺少 custom_main/inc/loc_secrets.h：复制 loc_secrets.example.h 为 loc_secrets.h 并按环境填写（该文件不入库）"
#  endif
#endif
#include "loc_secrets.h"

/* 与云端 DEVICE_SECRET 一致的共享私钥（务必在 loc_secrets.h 中替换）。 */
#ifndef LOC_DEVICE_SECRET
#define LOC_DEVICE_SECRET "CHANGE-ME-to-match-server-DEVICE_SECRET"
#endif

/* 返回 "SN|IMEI"（静态缓存，首次调用惰性计算）。 */
const char *loc_cred_username(void);

/* 返回推导出的 MQTT 密码（静态缓存，首次调用惰性计算）。 */
const char *loc_cred_password(void);

#endif /* LOC_CRED_H */
