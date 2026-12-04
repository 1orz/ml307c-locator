/**
 * @file    loc_cfg.c
 * @brief   运行配置 + flash 持久化（基于 cm_fs / LittleFS）
 *
 * 配置以一个定长二进制结构存于文件 LOC_CFG_FILE，带 magic+version+checksum 校验。
 * 加载失败（首次运行/文件损坏/版本不符）时回落默认值并重写文件。
 */
#include <stdint.h>
#include <string.h>

#include "cm_fs.h"

#include "loc_cfg.h"
#include "loc_dbg.h"

#define LOC_CFG_FILE     "loccfg"        /* 文件名（文件系统无目录，勿带路径） */
#define LOC_CFG_TMP      "loccfg.tmp"    /* 原子写临时文件（写满后改名为正式文件） */
#define LOC_CFG_MAGIC    0x4C4F4347u     /* 'L''O''C''G' */
#define LOC_CFG_VERSION  6               /* v6: 复用保留字节为 log_en(串口日志总开关)。旧记录 version 不符回落默认(安全迁移,重连后由服务端retained desired自动恢复) */

typedef struct
{
    uint32_t magic;
    uint16_t version;
    uint16_t loc_interval_s;     /* 定位上报间隔（移动时） */
    uint16_t status_interval_s;  /* 硬件状态上报间隔 */
    uint8_t  move_trigger;       /* 1=开启位移触发省流量 */
    uint8_t  agnss_cache_min;    /* AGNSS缓存复用时长(分钟)，0=关闭AGNSS */
    uint8_t  pm_profile;         /* 省电策略 0=常连 1=占空比 2=时段 (见 loc_pm.h) */
    uint8_t  log_en;             /* 串口日志总开关 1=输出 0=静默 (原 _rsv 保留字节, v6 起用) */
    uint16_t win_start_min;      /* 时段休眠起(分钟/日, UTC) */
    uint16_t win_end_min;        /* 时段休眠止(分钟/日, UTC) */
    uint16_t _rsv2;              /* 对齐填充，使 wake_period_s 落在4字节边界(偏移20) */
    uint32_t wake_period_s;      /* 强制汇报周期/占空比唤醒周期(s)，最大7天故用uint32 */
    uint32_t applied_ts;         /* 已应用的 desired 单调序号(防回放) */
    uint32_t checksum;           /* 前面所有字节之和 */
} loc_cfg_t;

/* 持久化到 flash 且按字节求 checksum，结构体必须无 padding。锁定布局，改字段顺序时编译即报错 */
typedef char _loc_cfg_size_check[(sizeof(loc_cfg_t) == 32) ? 1 : -1];

static loc_cfg_t s_cfg;

static uint32_t cfg_checksum(const loc_cfg_t *c)
{
    const uint8_t *p = (const uint8_t *)c;
    uint32_t sum = 0;
    /* 累加除末尾 checksum(4B) 外的所有字节 */
    for (size_t i = 0; i < sizeof(loc_cfg_t) - sizeof(uint32_t); i++)
        sum += p[i];
    return sum;
}

static void cfg_set_defaults(loc_cfg_t *c)
{
    memset(c, 0, sizeof(*c));
    c->magic            = LOC_CFG_MAGIC;
    c->version          = LOC_CFG_VERSION;
    c->loc_interval_s   = LOC_CFG_INT_DEFAULT;
    c->status_interval_s= LOC_CFG_STATUS_DEFAULT;
    c->move_trigger     = 1;
    c->agnss_cache_min  = LOC_CFG_AGNSS_DEFAULT;
    c->pm_profile       = LOC_CFG_PM_DEFAULT;
    c->log_en           = LOC_CFG_LOG_DEFAULT;
    c->_rsv2            = 0;
    c->wake_period_s    = LOC_CFG_WAKE_DEFAULT;
    c->win_start_min    = LOC_CFG_WIN_DEFAULT;
    c->win_end_min      = LOC_CFG_WIN_DEFAULT;
    c->applied_ts       = 0;   /* 首次开机基线序号：任何 ts>0 的 desired 都视为更新 */
}

/* 把 s_cfg 写入文件，返回 0 成功。
   原子写：先整包写入临时文件并关闭(数据完全落盘)，再 delete 旧文件 + move 改名。
   任一时刻正式文件要么是旧的完整配置、要么是新的完整配置，绝不出现半截文件——
   避免 open-truncate 后写到一半掉电导致配置全丢。
   (SDK 无 cm_fs_sync：cm_fs.h 中该接口被 #if 0 屏蔽/本平台不支持，故以 tmp+move 收窄掉电窗口。) */
static int cfg_save(void)
{
    s_cfg.checksum = cfg_checksum(&s_cfg);

    int32_t fd = cm_fs_open(LOC_CFG_TMP, CM_FS_WB);   /* 新建/清空只写临时文件 */
    if (fd < 0)
    {
        loc_dbg_printf("[CFG] open tmp for write fail: %d", (int)fd);
        return -1;
    }
    int32_t wn = cm_fs_write(fd, &s_cfg, sizeof(s_cfg));
    cm_fs_close(fd);

    if (wn != (int32_t)sizeof(s_cfg))
    {
        loc_dbg_printf("[CFG] write tmp short: %d", (int)wn);
        cm_fs_delete(LOC_CFG_TMP);
        return -1;
    }

    /* 先删旧文件(首次运行不存在，忽略其返回)，再把 tmp 改名为正式文件 */
    cm_fs_delete(LOC_CFG_FILE);
    if (cm_fs_move(LOC_CFG_TMP, LOC_CFG_FILE) != 0)
    {
        loc_dbg_printf("[CFG] move tmp->cfg fail");
        return -1;   /* tmp 仍保留完整数据，下次 load 会从 tmp 兜底恢复 */
    }

    loc_dbg_printf("[CFG] saved: loc=%us status=%us move=%d",
                   s_cfg.loc_interval_s, s_cfg.status_interval_s, s_cfg.move_trigger);
    return 0;
}

/* 从 fname 读入并做 magic/version/checksum 校验，合法则填入 *out 并返回 1。 */
static int cfg_read_valid(const char *fname, loc_cfg_t *out)
{
    if (cm_fs_exist(fname) != 1) return 0;
    int32_t fd = cm_fs_open(fname, CM_FS_RB);
    if (fd < 0) return 0;
    int32_t rn = cm_fs_read(fd, out, sizeof(*out));
    cm_fs_close(fd);
    return (rn == (int32_t)sizeof(*out) &&
            out->magic    == LOC_CFG_MAGIC &&
            out->version  == LOC_CFG_VERSION &&
            out->checksum == cfg_checksum(out)) ? 1 : 0;
}

void loc_cfg_load(void)
{
    loc_cfg_t tmp = {0};
    int valid = 0, from_tmp = 0;

    if (cfg_read_valid(LOC_CFG_FILE, &tmp))
    {
        valid = 1;
    }
    else if (cfg_read_valid(LOC_CFG_TMP, &tmp))   /* 掉电恰好卡在 delete/move 之间：从 tmp 兜底 */
    {
        valid = 1;
        from_tmp = 1;
    }

    if (valid)
    {
        s_cfg = tmp;
        loc_dbg_printf("[CFG] loaded%s: loc=%us status=%us move=%d",
                       from_tmp ? "(from tmp)" : "",
                       s_cfg.loc_interval_s, s_cfg.status_interval_s, s_cfg.move_trigger);
        if (from_tmp) cfg_save();   /* 用 tmp 数据重建正式文件 */
    }
    else
    {
        cfg_set_defaults(&s_cfg);
        loc_dbg_printf("[CFG] use defaults (no/invalid file)");
        cfg_save();   /* 落盘，方便后续直接改 */
    }
}

uint16_t loc_cfg_get_loc_interval(void)    { return s_cfg.loc_interval_s; }
uint16_t loc_cfg_get_status_interval(void) { return s_cfg.status_interval_s; }
int      loc_cfg_get_move_trigger(void)    { return s_cfg.move_trigger ? 1 : 0; }
uint8_t  loc_cfg_get_agnss_cache(void)     { return s_cfg.agnss_cache_min; }
uint32_t loc_cfg_get_applied_ts(void)      { return s_cfg.applied_ts; }
uint8_t  loc_cfg_get_pm_profile(void)      { return s_cfg.pm_profile; }
uint32_t loc_cfg_get_wake_period(void)     { return s_cfg.wake_period_s; }
uint16_t loc_cfg_get_win_start(void)       { return s_cfg.win_start_min; }
uint16_t loc_cfg_get_win_end(void)         { return s_cfg.win_end_min; }
uint8_t  loc_cfg_get_log_en(void)          { return s_cfg.log_en ? 1 : 0; }

int loc_cfg_apply_desired(long loc_sec, long status_sec, int move_on, long agnss_min,
                          long pm_profile, long wake_period, long win0, long win1,
                          long log_on, uint32_t ts)
{
    /* 全字段范围校验：用 long 入参先校验再转，避免越界值被强转截断成"合法"值。
       任一非法则整包拒绝，配置保持不变（不做部分写）。 */
    if (loc_sec     < LOC_CFG_INT_MIN    || loc_sec     > LOC_CFG_INT_MAX)    return -1;
    if (status_sec  < LOC_CFG_STATUS_MIN || status_sec  > LOC_CFG_STATUS_MAX) return -1;
    if (agnss_min   < 0                  || agnss_min   > LOC_CFG_AGNSS_MAX)  return -1;  /* 下限0(关闭) */
    if (pm_profile  < LOC_CFG_PM_MIN     || pm_profile  > LOC_CFG_PM_MAX)     return -1;
    if (wake_period < LOC_CFG_WAKE_MIN   || wake_period > LOC_CFG_WAKE_MAX)   return -1;
    if (win0        < LOC_CFG_WIN_MIN    || win0        > LOC_CFG_WIN_MAX)    return -1;
    if (win1        < LOC_CFG_WIN_MIN    || win1        > LOC_CFG_WIN_MAX)    return -1;
    if (log_on      < 0                  || log_on      > 1)                  return -1;

    s_cfg.loc_interval_s    = (uint16_t)loc_sec;
    s_cfg.status_interval_s = (uint16_t)status_sec;
    s_cfg.move_trigger      = move_on ? 1 : 0;
    s_cfg.agnss_cache_min   = (uint8_t)agnss_min;
    s_cfg.pm_profile        = (uint8_t)pm_profile;
    s_cfg.log_en            = (uint8_t)(log_on ? 1 : 0);
    s_cfg.wake_period_s     = (uint32_t)wake_period;
    s_cfg.win_start_min     = (uint16_t)win0;
    s_cfg.win_end_min       = (uint16_t)win1;
    s_cfg.applied_ts        = ts;
    return cfg_save();   /* 整包单次落盘 */
}
