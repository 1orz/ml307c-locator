/**
 * @file    loc_secrets.example.h
 * @brief   部署配置模板：MQTT 服务器地址、账号、一机一密私钥
 *
 * 用法：把本文件复制为同目录下的 loc_secrets.h，按自己的环境填写。
 *   cp custom_main/inc/loc_secrets.example.h custom_main/inc/loc_secrets.h
 *
 * loc_secrets.h 已列入 .gitignore，只存在于本地，切勿提交到仓库。
 * 缺少 loc_secrets.h 时编译会直接报错（见 loc_cred.h）。
 */
#ifndef LOC_SECRETS_H
#define LOC_SECRETS_H

/* MQTT 服务器（MQTTS，单向 TLS；CA 证书见 loc_ca_cert.h） */
#define LOC_MQTT_HOST          "mqtt.example.com"   /* 服务器域名或 IP          */
#define LOC_MQTT_PORT          8883                 /* MQTTS 端口               */

/* 共享账号（LOC_USE_DERIVED_CRED=0 时使用）。无鉴权则都设为 NULL。 */
#define LOC_MQTT_USERNAME      "CHANGE-ME"
#define LOC_MQTT_PASSWORD      "CHANGE-ME"

/* 一机一密开关：
 *   0 = 使用上面的共享账号；
 *   1 = username="SN|IMEI"，password=HMAC(LOC_DEVICE_SECRET,"v1|SN|IMEI")[:32]（见 loc_cred.h）。
 *       需服务端 broker 已接入 /api/mqtt/auth 鉴权，否则设备会鉴权失败掉线。 */
#define LOC_USE_DERIVED_CRED   0

/* 一机一密共享私钥，必须与服务端 DEVICE_SECRET 一致（仅 LOC_USE_DERIVED_CRED=1 时使用）。 */
#define LOC_DEVICE_SECRET      "CHANGE-ME-to-match-server-DEVICE_SECRET"

#endif /* LOC_SECRETS_H */
