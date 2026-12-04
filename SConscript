# -*- coding: utf-8 -*-
# SPDX-License-Identifier: MPL-2.0
#
# custom_main 模块构建脚本，由 ML307C OpenCPU SDK 根目录的 SConstruct 调用。
# 用法：把本仓库放到 SDK 的 custom/ 目录下，在 SDK 根目录执行
#   scons                 # 固件版本取默认值
#   scons app_ver=1.0.1   # 指定固件语义版本（OTA 版本比较以此为准）

Import('env')
import os
import subprocess
import time
from ModuleBuild import *

module = 'custom_main'           # 模块名，SDK 内不得重名
current_dir = Dir('.').abspath   # 即本仓库根目录（SDK 的 custom/）
target = None

# 源文件：ram_* 运行在 RAM，flash_* 运行在 flash（XIP）
ram_source_files = [
    'custom_main/src/custom_main.c',
    'custom_main/src/loc_mqtt.c',
    'custom_main/src/loc_net.c',
    'custom_main/src/loc_diag.c',
    'custom_main/src/loc_dbg.c',
    'custom_main/src/loc_cfg.c',
    'custom_main/src/loc_status.c',
    'custom_main/src/loc_ntp.c',
    'custom_main/src/loc_agnss.c',
    'custom_main/src/loc_id.c',
    'custom_main/src/loc_at.c',
    'custom_main/src/loc_locaux.c',
    'custom_main/src/loc_led.c',
    'custom_main/src/loc_cred.c',
    'custom_main/src/loc_ota.c',
    'custom_main/src/loc_pm.c'
]

flash_source_files = [
]

# 头文件目录：public_* 对其他模块可见，private_* 仅本模块使用
public_incs = [
]

private_incs = [
    current_dir + '/custom_main/inc',
    current_dir + '/../src/modem',   # SDK 的 cm_modem.h (cm_modem_get_pdp_state)
]


# 应用固件版本，经 -D 注入（见 custom_main/inc/app_version.h）：
#   APP_FW_VERSION = 语义版本 MAJOR.MINOR.PATCH，取值优先级：
#                    SDK EnvironConfig.VersionConfig.APP_FW_SEMVER（若有）> 命令行 app_ver= > '0.0.0-dev'
#   APP_FW_BUILD   = 构建时间戳.git 短哈希，仅用于排障追溯
def _version_config():
    try:
        from EnvironConfig import VersionConfig
        return VersionConfig
    except ImportError:
        return None


def _fw_semver():
    vc = _version_config()
    semver = getattr(vc, 'APP_FW_SEMVER', None) if vc else None
    return semver or ARGUMENTS.get('app_ver', '0.0.0-dev')


def _fw_build():
    vc = _version_config()
    if vc is not None and hasattr(vc, 'get_app_fw_build'):
        return vc.get_app_fw_build()
    try:
        git_hash = subprocess.check_output(
            ['git', '-C', current_dir, 'rev-parse', '--short', 'HEAD'],
            stderr=subprocess.STDOUT).decode().strip() or 'nogit'
    except Exception:
        git_hash = 'nogit'
    return '%s.%s' % (time.strftime('%Y%m%d%H%M%S', time.localtime()), git_hash)


cpp_defines = [
    ('APP_FW_VERSION', '\\"%s\\"' % _fw_semver()),
    ('APP_FW_BUILD',   '\\"%s\\"' % _fw_build()),
]

mod = ModuleBuild(env,
        name = module,
        ram_srcs = ram_source_files,
        flash_srcs = flash_source_files,
        pub_incs = public_incs,
        pri_incs = private_incs,
        cpp_define = cpp_defines
)

target = mod.build_object()

Return('target')
