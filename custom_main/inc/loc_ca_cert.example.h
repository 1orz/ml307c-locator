/**
 * @file    loc_ca_cert.example.h
 * @brief   MQTT 服务器 CA 证书模板（单向 TLS 校验服务器用）
 *
 * 用法：用自己 broker 的 CA 证书生成同目录下的 loc_ca_cert.h（已列入 .gitignore，不入库）：
 *   python tools/gen_ca_header.py /path/to/ca.crt custom_main/inc/loc_ca_cert.h
 *
 * 也可以把本文件复制为 loc_ca_cert.h，再把下面的占位内容换成 CA 证书 PEM 的每一行。
 * 固件关闭 TLS 校验（LOC_TLS_VERIFY=0）时不会用到证书，但仍需该文件存在才能编译。
 */
#ifndef __LOC_CA_CERT_H__
#define __LOC_CA_CERT_H__

static const char *s_ca_cert =
"-----BEGIN CERTIFICATE-----\n"
"REPLACE-WITH-YOUR-CA-CERTIFICATE\n"
"-----END CERTIFICATE-----\n";

#endif /* __LOC_CA_CERT_H__ */
