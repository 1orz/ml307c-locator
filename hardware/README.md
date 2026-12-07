# 硬件（PCB）

ML307C-GC 4G Cat.1 + GNSS 定位器主板，KiCad 10 工程。与本仓库 [`custom_main/`](../custom_main/) 固件配套。

| 顶面 | 底面 |
|---|---|
| ![top](docs/render_top.png) | ![bottom](docs/render_bottom.png) |

> 渲染图中模组、天线等无 3D 模型，只显示封装。

## 状态

- 版本 **v1.2.3**（2026-07-14），设计历史见 [`CHANGELOG.md`](CHANGELOG.md)。
- DRC：无短路 / 间距 / 孔距类错误；剩余项均已归因（见下文「DRC / ERC 现状」）。
- **首板尚未经过实测验证**（射频性能、功耗、电池链压降等均待实测）。打样前请通读「已知问题」。

## 规格

| 项 | 值 |
|---|---|
| 尺寸 | 38.1 × 60.1 mm，圆角，无安装孔（靠外壳固定） |
| 板材 | 4 层，1.6 mm，双面贴片 |
| 模组 | U1 中移物联 ML307C-GC（LGA-109，LCSC C48982540），OpenCPU |
| 供电 | 单节锂电池（JST-PH 3P，含 NTC）直供模组 VBAT；USB-C 5V / 太阳能板（4.5~6 V）仅用于充电 |
| 充电 | TP4056，R3=1.2k → 约 900 mA 恒流；USB 与太阳能经 SS34 二极管或门 |
| 电池保护 | DW01A + 2× FS8205A 并联；入口 AO3401A 防反接 |
| 4G 天线 | 板载弹簧天线（DL-T023-4GW），可改焊 0R 切到 U.FL（J3） |
| GNSS 天线 | 18×18×4 无源陶瓷贴片（GPS L1），预留 U.FL（J5，DNP 支路） |
| SIM | Nano SIM 卡座（SMN-303）+ eSIM MFF2 预留（U10，默认 DNP） |
| 传感器 | BMA400 三轴加速度计（I²C 0x14，INT1 → 模组 pin81） |
| 音频 | NS4150B D 类功放 + 喇叭焊盘（PWM0 发声）；ES8311 Codec 预留（DNP） |
| 遥测 | 电池电压（ADC1 分压）、太阳能电压（ADC0 分压）、充电状态（CHRG/STDBY） |
| 调试 | H1 排针（3.3V UART + DTR）、USB（下载/AT）、测试点（DBG UART、GNSS TX、PWRKEY、RESET、VDD_EXT） |

## 目录

| 路径 | 说明 |
|---|---|
| `ML307_Locator.kicad_pro/.kicad_sch/.kicad_pcb` | KiCad 工程（原理图单页） |
| `ML307_Locator.kicad_dru` | 自定义 DRC 规则（RF 网络与铺铜间距 ≥0.25 mm） |
| `ML307_Locator.kicad_sym` / `ML307_Locator.pretty/` | 工程专用符号库 / 封装库（模组 LGA-109、天线、SIM 座、麦克风） |
| `fp-lib-table` / `sym-lib-table` | 工程库表（使用 `${KIPRJMOD}` 相对路径） |
| `fab/ML307_Locator_gerber_v1.2.3.zip` | 生产用 Gerber + 钻孔（PTH/NPTH 分开） |
| `fab/ML307_Locator_bom.csv` / `_cpl.csv` | 嘉立创 SMT 格式 BOM / 坐标文件（DNP 已剔除出 CPL） |
| `docs/ML307_Locator_schematic.pdf` | 原理图 PDF |
| `LICENSE` | CERN-OHL-S-2.0 许可证全文 |

## 接口定义

**H1（1×8，2.54 mm，3.3V 电平）**

| 脚 | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|---|---|---|---|---|---|---|---|---|
| 信号 | VBUS(5V) | GND | BAT_P(电池轨) | 3V3 | TXD | RXD | DTR | GND |

TXD/RXD/DTR 是模组 UART0（1.8V）经三极管电平转换后的 3.3V 信号；3V3 由 XC6206 提供，只够上拉用（mA 级），不要外部取电。

**J2（JST-PH 3P）电池**：1 = BAT+，2 = NTC，3 = BAT−。也可直接焊盘焊接：TP7 B+ / TP8 NTC / TP9 B−。

**其他焊盘**：TP10/TP11 太阳能 + / −，TP12/TP13 喇叭 + / −。

**按键**：SW1 = BOOT（按住上电进入 USB 下载模式），SW2 = 用户键 KEY1。

**指示灯**：LED1 红 = 充电中，LED2 绿 = 充满，LED3 红 = 网络灯（固件驱动）。

## 模组引脚分配（固件相关）

| 模组脚 | 功能 | 网络 / 用途 |
|---|---|---|
| 7 | PWR_ON/OFF | R7 4.7k 常态下拉 = 上电自动开机（**无电源键，`cm_pm_poweroff()` 后会被立即拉起**） |
| 9 | ADC0 | 太阳能电压：`V_solar = ADC0 × 6.0`（1M / 200k） |
| 96 | ADC1 | 电池电压：`V_bat = ADC1 × 4.333`（1M / 300k，源阻抗高，建议多次采样取中值 + 首板两点校准） |
| 16 | GPIO4 | 网络灯（经 Q1 驱动 LED3），固件 `loc_led.c` |
| 76 | GPIO0 | KEY1 用户键（R30 100k 上拉，按下为低） |
| 74 | PWM0 | 功放音频输入（蜂鸣发声） |
| 25 | STATE | 功放使能 PA_EN（高有效） |
| 66 / 67 | IIC1 SDA / SCL | BMA400（0x14）、ES8311（DNP，0x18） |
| 81 | GPIO6 | BMA400 INT1（ACC_INT） |
| 82 | BOOT_MODE | SW1 经 R8 1k 拉低进下载模式，平时悬空 |
| 17 / 18 / 19 | UART0 RXD/TXD/DTR | → 电平转换 → H1 |
| 38 / 39 | DBG RXD/TXD | 测试点 TP3/TP4 |
| 29 | GNSS_TXD | 测试点 TP5（NMEA 观测） |
| 11–14, 79 | USIM0 + DET | Nano SIM 卡座（插卡 = DET 高） |
| 62–65 | USIM1 | eSIM MFF2（DNP，仅 1.8V；切换用 `AT+MUECONFIG="simswap"` 等软件方式） |
| 59 / 60 / 61 | USB D+ / D− / VBUS 检测 | USB-C（经 USBLC6 ESD） |
| 35 / 2 | ANT_MAIN / ANT_GNSS | 4G / GNSS 射频，各带 π 型匹配预留（默认 0R 直通） |

注意：

- 硬件**没有欠压锁定（UVLO）**，DW01A 要到约 2.4 V 才断开，而模组 VBAT 下限 3.4 V —— 低电保护必须由固件根据 ADC 读数兜底（见 [`custom_main/FIRMWARE_TODO.md`](../custom_main/FIRMWARE_TODO.md)）。
- pin81 / pin66 / pin67 只在 OpenCPU 固件下可用；如换 ML307A 系列，pin81 为 RSV，加速度计中断需改轮询。
- 模组 pin3~6 在 ML307C 上是 RSV，模拟麦克风链路（MK1 / C46 / C47 / R48）因此默认 DNP。

## 打开与修改工程

- 需要 **KiCad 10** 及以上（文件格式 20260101 / 20260206，旧版本无法打开）。
- 库表使用 `${KIPRJMOD}`，克隆后直接打开 `ML307_Locator.kicad_pro` 即可，不需要额外配置库路径。
- **执行「从原理图更新 PCB」（F8）之前请先看这里**：PCB 中的网络名不带层级前缀（`GND`），原理图生成的网络名带 `/` 前缀（`/GND`），所以 DRC 的「原理图一致性」检查会报约 200 条 `net_conflict`，这些只是命名差异，连接关系一致。一旦执行更新，所有网络会被改名为 `/xxx`，`ML307_Locator.kicad_dru` 里按网络名写的 RF 间距规则会**静默失效**，需要同步修改规则里的网络名。

## 生产

- 直接使用 `fab/ML307_Locator_gerber_v1.2.3.zip`（已核对，与当前 `.kicad_pcb` 导出的铜层 / 阻焊 / 钢网 / 钻孔一致）。
- **叠层 / 阻抗**：RF 走线 0.38 mm 按 50 Ω 设计，前提是 L1–L2 介质约 0.2 mm（例如嘉立创 JLC04161H-7628 叠层）。工程内的 KiCad 叠层是默认值（0.48 mm），**不代表实际叠层**；下单时请指定上述叠层或阻抗控制，并用板厂计算器复核线宽。USB 差分仅用于下载/调试，未严格做 90 Ω 控制。
- BOM 中阻容的 LCSC 编号留空，由板厂按值匹配；D3/D4 必须是 0.25 pF 的 PESD0402-140（C10662），不要被匹配成同名 7 pF 型号。
- 默认不贴（DNP）：π 型匹配电容、R15（U.FL 切换）、GNSS 外接支路（C32）、ES8311 及其外围（U7 / C36 / C38–C44 / C48–C52 等）、模拟麦克风链路（MK1 / C46 / C47 / R48）、eSIM（U10）。
- 打样前请确认模组 U1 和 GNSS 天线 ANT2 的库存。

## DRC / ERC 现状

用 KiCad 10.0.4 复核（`kicad-cli pcb drc --schematic-parity`，`kicad-cli sch erc`）：

- **DRC 违规**：无短路、间距、孔距、重复过孔类错误。
  - `starved_thermal` ×23：铺铜热焊盘辐条不足，属于工艺提示。
  - `courtyards_overlap` ×2：MK1↔D7、C34↔R49，各有一个是 DNP 件。
  - `track_dangling` ×16：都是 DNP 支路上的短桩。
  - `lib_footprint_mismatch` ×6：板上封装副本与库不同步，库已回写 ANT2。
  - 其余是丝印类告警，约 450 条，优先级低。
- **未连接 ×16**：
  - 11 条是 GND 铺铜岛之间的记账项，电气上不影响。
  - C32.1：GNSS 外接选装支路，DNP。
  - IIC1_SCL / IIC1_SDA / PCM_DOUT：ES8311（DNP）支路。
  - VBUS→D1：浪涌 TVS 差 0.75 mm 未连通。USB 本身已有 USBLC6 做 ESD。
- **ERC**：0 错误、23 条警告，均为离网格端点、库格式差异和标签告警。

## 已知问题 / v1.3 待改

- **电池放电链压降**：2 A 峰值时整链约 0.38 V。3.8 V 电池下模组端约 3.42 V，刚好高于 3.4 V 下限；电池在 3.6 V 以下时会越限，只能靠固件低压保护兜底。可以把 Q5 换成低 Rdson 的 P-MOS（如 DMP2045U）。
- **天线布局**（需结合外壳）：
  - ANT1 馈点距 USB-C 外壳投影只有 0.53 mm，建议右移 ≥5 mm 并预留 π 匹配。
  - ANT2 压在板角，两侧地不对称。
  - 首板必须实测 TRP/TIS 和 GNSS C/N0。
- **GNSS 贴片带宽**：KH-GPS181804-WY 是 1575.42 MHz 窄带天线，可收 GPS L1 / QZSS / Galileo / BDS B1C；BDS B1I 和 GLONASS 不在带内。同封装有宽带三模贴片可以替换。
- **DW01A 过流阈值**：双 FS8205A 并联后实际约 6~7 A，偏高。
- **D6（SS34）压降**：使 TP4056 提前进入限流，充电变慢。可换低 Vf 二极管或理想二极管。
- **STATE(25) 直驱功放使能**：模组休眠时功放可能常使能，多耗约 3~4 mA。启用音频时建议改接 GPIO。
- **模组 LGA 边缘焊盘**：外伸 0.9 mm，官方推荐 1.3 mm。修改需要重排模组四周的逃逸布线。
- **TP4056 散热**：EP 下方没有散热过孔，被内层走线占用。
- **器件布局**：
  - 9 个器件距模组不足 3 mm。
  - U6（SIM ESD）距卡座 11.3 mm 偏远。
  - R26/C15 距 U1.61 偏远。
- **USB**：差分对内等长差约 8 mm，没有共模电感；USBLC6 结电容略超手册推荐。
- **无电池时**：只接 USB 不能可靠开机，必须装电池。
- **长期插电**：没有 power-path，电池会顶部微循环。

## 许可证

本目录（硬件设计）以 **CERN Open Hardware Licence Version 2 – Strongly Reciprocal** 发布，全文见 [`LICENSE`](LICENSE)。

```
Copyright (c) 2026 1orz
SPDX-License-Identifier: CERN-OHL-S-2.0
Source Location: https://github.com/1orz/ml307c-locator
```

- 你可以自由使用、研究、修改、分享本设计，并基于它制造、销售产品。
- 对外分发修改后的设计，或基于本设计（含修改版）制造的产品时，必须以 CERN-OHL-S-2.0 提供完整的设计源文件（KiCad 工程），并保留上面的 Source Location 及许可声明；在可行的情况下，在产品上标注 Source Location。
- ML307C 模组、天线、芯片等外购器件属于许可证中的「可获得元器件」（Available Component）：只需使用其公开的接口资料，不要求公开器件内部设计。
- 本仓库其余部分（固件、后端、前端）使用 [MPL-2.0](../LICENSE)，与本目录相互独立。

模组、天线等器件的规格和封装尺寸来自各厂商公开资料；中移物联网的模组手册原件不在本仓库内。
