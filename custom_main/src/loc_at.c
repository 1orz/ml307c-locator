/**
 * @file    loc_at.c
 * @brief   modem/AT/GNSS 查询串行化锁实现
 */
#include <stddef.h>
#include <string.h>

#include "cm_os.h"
#include "cm_virt_at.h"
#include "loc_at.h"

static osMutexId_t s_at_mtx = NULL;

void loc_at_init(void)
{
    if (s_at_mtx == NULL)
        s_at_mtx = osMutexNew(NULL);
}

void loc_at_lock(void)
{
    if (s_at_mtx) osMutexAcquire(s_at_mtx, osWaitForever);
}

void loc_at_unlock(void)
{
    if (s_at_mtx) osMutexRelease(s_at_mtx);
}

/* SDK 同步接口响应上限：cm_virt_at.h 注明 rsp_len 最大返回 1024 字节、rsp 需提前
   分配足够空间。rsp_len 是纯【输出】参数，SDK 不感知调用方缓冲大小，会按实际响应
   长度（最多 1024）写入 rsp——故必须提供 >=1025 的接收缓冲，否则长响应（AT+COPS=?
   /AT+CLAC 等）会越过调用方小缓冲写坏栈。该缓冲仅在 loc_at 锁内独占使用，用 static
   避免占用调用方任务栈，天然串行化无并发风险。 */
#define LOC_AT_RSP_MAX   1024
static uint8_t s_at_rsp[LOC_AT_RSP_MAX + 1];

int loc_at_read_iccid(char *out, int outsz)
{
    if (out == NULL || outsz < 21) return -1;
    out[0] = '\0';

    int32_t rl = 0;
    if (cm_virt_at_send_sync((const uint8_t *)"AT+MCCID\r\n", s_at_rsp, &rl, 2) != 0)
        return -1;
    if (rl < 0) rl = 0;
    if (rl > LOC_AT_RSP_MAX) rl = LOC_AT_RSP_MAX;
    s_at_rsp[rl] = '\0';

    const char *p = strstr((const char *)s_at_rsp, "+MCCID:");
    if (p == NULL) return -1;
    p += 7;
    while (*p == ' ' || *p == '"') p++;   /* 手册无引号；容忍空格/引号变体 */

    int n = 0;
    while (n < outsz - 1 &&
           ((p[n] >= '0' && p[n] <= '9') ||
            (p[n] >= 'A' && p[n] <= 'F') || (p[n] >= 'a' && p[n] <= 'f')))
    {
        out[n] = p[n];
        n++;
    }
    out[n] = '\0';
    return out[0] ? 0 : -1;
}

int loc_at_exec(const char *at, char *rsp, int rsp_sz, int timeout_s)
{
    if (at == NULL || rsp == NULL || rsp_sz < 2) return -1;

    /* 规范化结尾：去掉已有 \r\n，统一补一个 \r\n */
    char cmd[256];
    int n = (int)strlen(at);
    if (n > (int)sizeof(cmd) - 3) n = (int)sizeof(cmd) - 3;
    memcpy(cmd, at, n);
    while (n > 0 && (cmd[n - 1] == '\r' || cmd[n - 1] == '\n')) n--;
    cmd[n++] = '\r';
    cmd[n++] = '\n';
    cmd[n]   = '\0';

    if (timeout_s < 1) timeout_s = 1;
    if (timeout_s > 5) timeout_s = 5;   /* 官方：同步接口不建议 >5s；且持锁期间会阻塞其他任务 */

    /* rl 初值对 SDK 无意义（纯输出参数），传 0 即可；用 static 大缓冲接收，返回后再
       按调用方缓冲截断拷贝。整个收发在 AT 锁内完成，s_at_rsp 独占。 */
    int32_t rl = 0;
    loc_at_lock();
    int32_t ret = cm_virt_at_send_sync((const uint8_t *)cmd, s_at_rsp,
                                       &rl, (uint32_t)timeout_s);
    if (ret == 0)
    {
        if (rl < 0) rl = 0;
        if (rl > LOC_AT_RSP_MAX) rl = LOC_AT_RSP_MAX;
        if (rl > rsp_sz - 1) rl = rsp_sz - 1;   /* 再按调用方缓冲截断 */
        memcpy(rsp, s_at_rsp, (size_t)rl);
        rsp[rl] = '\0';
    }
    loc_at_unlock();

    if (ret != 0) return -1;
    return (int)rl;
}
