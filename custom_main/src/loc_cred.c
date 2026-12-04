/**
 * @file    loc_cred.c
 * @brief   一机一密凭据推导：自带 SHA-256 / HMAC-SHA256 / Base64URL（无外部依赖）。
 *
 * 与云端 internal/auth/devicecred.go 的 DeviceMQTTPassword 保持字节级一致：
 *   password = Base64URL(HMAC-SHA256(secret, "v1|"+SN+"|"+IMEI))[:32]
 *
 * SHA-256 为公开算法的紧凑实现（结构参考 Brad Conte 的 crypto-algorithms，public domain）；本机无工具链，未编译验证，烧录前请在工程内编译。
 */
#include "loc_cred.h"
#include "loc_id.h"

#include <string.h>
#include <stdint.h>
#include <stdio.h>
#include <stddef.h>

#include "cm_sys.h"  /* cm_sys_get_imei */

/* ---------- SHA-256 ---------- */
typedef struct {
    uint32_t state[8];
    uint64_t bitlen;
    uint8_t  data[64];
    uint32_t datalen;
} sha256_ctx;

#define ROTR(x, n) (((x) >> (n)) | ((x) << (32 - (n))))

static const uint32_t K256[64] = {
    0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
    0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
    0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
    0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
    0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
    0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
    0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
    0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2};

static void sha256_transform(sha256_ctx *c, const uint8_t *d) {
    uint32_t m[64], a, b, e, f, g, h, t1, t2, cc, dd;
    int i, j;
    for (i = 0, j = 0; i < 16; i++, j += 4)
        m[i] = ((uint32_t)d[j] << 24) | ((uint32_t)d[j + 1] << 16) | ((uint32_t)d[j + 2] << 8) | ((uint32_t)d[j + 3]);
    for (; i < 64; i++)
        m[i] = (ROTR(m[i - 2], 17) ^ ROTR(m[i - 2], 19) ^ (m[i - 2] >> 10)) + m[i - 7] +
               (ROTR(m[i - 15], 7) ^ ROTR(m[i - 15], 18) ^ (m[i - 15] >> 3)) + m[i - 16];
    a = c->state[0]; b = c->state[1]; cc = c->state[2]; dd = c->state[3];
    e = c->state[4]; f = c->state[5]; g = c->state[6]; h = c->state[7];
    for (i = 0; i < 64; i++) {
        t1 = h + (ROTR(e, 6) ^ ROTR(e, 11) ^ ROTR(e, 25)) + ((e & f) ^ (~e & g)) + K256[i] + m[i];
        t2 = (ROTR(a, 2) ^ ROTR(a, 13) ^ ROTR(a, 22)) + ((a & b) ^ (a & cc) ^ (b & cc));
        h = g; g = f; f = e; e = dd + t1; dd = cc; cc = b; b = a; a = t1 + t2;
    }
    c->state[0] += a; c->state[1] += b; c->state[2] += cc; c->state[3] += dd;
    c->state[4] += e; c->state[5] += f; c->state[6] += g; c->state[7] += h;
}

static void sha256_init(sha256_ctx *c) {
    c->datalen = 0; c->bitlen = 0;
    c->state[0] = 0x6a09e667; c->state[1] = 0xbb67ae85; c->state[2] = 0x3c6ef372; c->state[3] = 0xa54ff53a;
    c->state[4] = 0x510e527f; c->state[5] = 0x9b05688c; c->state[6] = 0x1f83d9ab; c->state[7] = 0x5be0cd19;
}

static void sha256_update(sha256_ctx *c, const uint8_t *data, size_t len) {
    for (size_t i = 0; i < len; i++) {
        c->data[c->datalen++] = data[i];
        if (c->datalen == 64) { sha256_transform(c, c->data); c->bitlen += 512; c->datalen = 0; }
    }
}

static void sha256_final(sha256_ctx *c, uint8_t *hash) {
    uint32_t i = c->datalen;
    c->data[i++] = 0x80;
    if (c->datalen < 56) {
        while (i < 56) c->data[i++] = 0;
    } else {
        while (i < 64) c->data[i++] = 0;
        sha256_transform(c, c->data);
        memset(c->data, 0, 56);
    }
    c->bitlen += (uint64_t)c->datalen * 8;
    for (int j = 7; j >= 0; j--) c->data[56 + (7 - j)] = (uint8_t)(c->bitlen >> (j * 8));
    sha256_transform(c, c->data);
    for (i = 0; i < 8; i++)
        for (int j = 0; j < 4; j++) hash[i * 4 + j] = (uint8_t)(c->state[i] >> (24 - j * 8));
}

/* ---------- HMAC-SHA256 ---------- */
static void hmac_sha256(const uint8_t *key, size_t keylen, const uint8_t *msg, size_t msglen, uint8_t out[32]) {
    uint8_t k[64], ipad[64], opad[64], inner[32];
    sha256_ctx c;
    memset(k, 0, sizeof(k));
    if (keylen > 64) {
        sha256_init(&c); sha256_update(&c, key, keylen); sha256_final(&c, k);
    } else {
        memcpy(k, key, keylen);
    }
    for (int i = 0; i < 64; i++) { ipad[i] = k[i] ^ 0x36; opad[i] = k[i] ^ 0x5c; }
    sha256_init(&c); sha256_update(&c, ipad, 64); sha256_update(&c, msg, msglen); sha256_final(&c, inner);
    sha256_init(&c); sha256_update(&c, opad, 64); sha256_update(&c, inner, 32); sha256_final(&c, out);
}

/* ---------- Base64URL (无填充) ---------- */
static void base64url(const uint8_t *in, size_t inlen, char *out) {
    static const char T[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
    size_t i = 0, o = 0;
    while (i + 3 <= inlen) {
        uint32_t n = ((uint32_t)in[i] << 16) | ((uint32_t)in[i + 1] << 8) | in[i + 2];
        out[o++] = T[(n >> 18) & 63]; out[o++] = T[(n >> 12) & 63];
        out[o++] = T[(n >> 6) & 63];  out[o++] = T[n & 63];
        i += 3;
    }
    if (inlen - i == 1) {
        uint32_t n = (uint32_t)in[i] << 16;
        out[o++] = T[(n >> 18) & 63]; out[o++] = T[(n >> 12) & 63];
    } else if (inlen - i == 2) {
        uint32_t n = ((uint32_t)in[i] << 16) | ((uint32_t)in[i + 1] << 8);
        out[o++] = T[(n >> 18) & 63]; out[o++] = T[(n >> 12) & 63]; out[o++] = T[(n >> 6) & 63];
    }
    out[o] = '\0';
}

/* ---------- 对外接口（静态缓存，惰性计算一次） ---------- */
static char s_username[48];
static char s_password[40];
static int  s_ready = 0;

static void ensure(void) {
    if (s_ready) return;
    const char *sn = loc_id_dev();
    char imei[16] = {0};
    /* IMEI 读取失败则不缓存(s_ready 不置位)，下次调用重试——避免用空 IMEI 推导出错误的
       username/password 并被永久缓存(开机 SIM/modem 未就绪时可能读失败)。 */
    if (cm_sys_get_imei(imei) != 0 || imei[0] == '\0') return;
    if (sn == NULL) sn = "";

    /* username = "SN|IMEI" */
    snprintf(s_username, sizeof(s_username), "%s|%s", sn, imei);

    /* msg = "v1|SN|IMEI" */
    char msg[80];
    snprintf(msg, sizeof(msg), "v1|%s|%s", sn, imei);

    uint8_t mac[32];
    char b64[48];
    hmac_sha256((const uint8_t *)LOC_DEVICE_SECRET, strlen(LOC_DEVICE_SECRET),
                (const uint8_t *)msg, strlen(msg), mac);
    base64url(mac, sizeof(mac), b64);
    b64[32] = '\0'; /* 取前 32 位，与云端一致 */
    strncpy(s_password, b64, sizeof(s_password) - 1);
    s_password[sizeof(s_password) - 1] = '\0';
    s_ready = 1;
}

const char *loc_cred_username(void) { ensure(); return s_username; }
const char *loc_cred_password(void) { ensure(); return s_password; }
