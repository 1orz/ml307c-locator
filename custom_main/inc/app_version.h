/**
 * @file    app_version.h
 * @brief   应用固件版本号（OTA 用）
 *
 * APP_FW_VERSION / APP_FW_BUILD 由构建系统(scons)经 -D 注入：
 *   - APP_FW_VERSION：语义化版本 MAJOR.MINOR.PATCH。发版时在 SDK 根目录执行
 *     `scons app_ver=X.Y.Z` 指定（见仓库根 SConscript；未指定为 0.0.0-dev）。
 *     OTA 决策与差分包(from→to)匹配以此为准，必须可靠、唯一、单调。
 *   - APP_FW_BUILD：构建时间戳.git短哈希，仅排障追溯，不参与版本比较。
 *
 * 未经 scons 注入时（如 IDE 单文件编译、误用其他构建路径）回落占位值，
 * 保证可编译；此时上报/打印的版本为 "0.0.0-dev"，便于识别非正式固件。
 */
#ifndef __APP_VERSION_H__
#define __APP_VERSION_H__

#ifndef APP_FW_VERSION
#define APP_FW_VERSION "0.0.0-dev"
#endif

#ifndef APP_FW_BUILD
#define APP_FW_BUILD "unknown"
#endif

#endif /* __APP_VERSION_H__ */
