/**
 * @file    loc_id.c
 * @brief   设备身份与 MQTT topic（运行时按模组 SN 构建）
 */
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#include "cm_sys.h"

#include "loc_id.h"
#include "loc_dbg.h"

/* topic 缓冲：base(≤24) + '/' + dev(≤40) + "/cmd/ack"(≤9) + '\0' */
#define LOC_ID_DEV_MAX   40
#define LOC_ID_TOPIC_MAX 96

static char s_dev[LOC_ID_DEV_MAX]      = {0};
static char s_t_location[LOC_ID_TOPIC_MAX]  = {0};
static char s_t_status[LOC_ID_TOPIC_MAX]    = {0};
static char s_t_telemetry[LOC_ID_TOPIC_MAX] = {0};
static char s_t_locinfo[LOC_ID_TOPIC_MAX]   = {0};
static char s_t_cmd[LOC_ID_TOPIC_MAX]       = {0};
static char s_t_ack[LOC_ID_TOPIC_MAX]       = {0};
static char s_t_config[LOC_ID_TOPIC_MAX]    = {0};
static char s_t_config_rep[LOC_ID_TOPIC_MAX]= {0};
static int  s_inited = 0;

/* 仅保留 topic 安全字符，其余替换为 '_' */
static void sanitize(char *s)
{
    for (; *s; s++)
    {
        char c = *s;
        int ok = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
                 (c >= '0' && c <= '9') || c == '_' || c == '-';
        if (!ok) *s = '_';
    }
}

void loc_id_init(void)
{
    if (s_inited) return;

    char sn[CM_SN_LEN] = {0};
    if (cm_sys_get_sn(sn) != 0 || sn[0] == '\0')
    {
        loc_dbg_printf("[ID] get_sn fail, use 'unknown'");
        strcpy(sn, "unknown");
    }

    strncpy(s_dev, sn, sizeof(s_dev) - 1);
    s_dev[sizeof(s_dev) - 1] = '\0';
    sanitize(s_dev);

    snprintf(s_t_location,  sizeof(s_t_location),  "%s/%s/location",  LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_status,    sizeof(s_t_status),    "%s/%s/status",    LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_telemetry, sizeof(s_t_telemetry), "%s/%s/telemetry", LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_locinfo,   sizeof(s_t_locinfo),   "%s/%s/locinfo",   LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_cmd,       sizeof(s_t_cmd),       "%s/%s/cmd",       LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_ack,       sizeof(s_t_ack),       "%s/%s/cmd/ack",   LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_config,    sizeof(s_t_config),    "%s/%s/config",    LOC_TOPIC_BASE, s_dev);
    snprintf(s_t_config_rep,sizeof(s_t_config_rep),"%s/%s/config/reported", LOC_TOPIC_BASE, s_dev);

    s_inited = 1;
    loc_dbg_printf("[ID] dev=%s", s_dev);
    loc_dbg_printf("[ID] topic=%s/<sn>/{location,status,cmd,cmd/ack}", LOC_TOPIC_BASE);
}

const char *loc_id_dev(void)             { return s_dev; }
const char *loc_id_topic_location(void)  { return s_t_location; }
const char *loc_id_topic_status(void)    { return s_t_status; }
const char *loc_id_topic_telemetry(void) { return s_t_telemetry; }
const char *loc_id_topic_locinfo(void)   { return s_t_locinfo; }
const char *loc_id_topic_cmd(void)       { return s_t_cmd; }
const char *loc_id_topic_ack(void)       { return s_t_ack; }
const char *loc_id_topic_config(void)          { return s_t_config; }
const char *loc_id_topic_config_reported(void) { return s_t_config_rep; }
