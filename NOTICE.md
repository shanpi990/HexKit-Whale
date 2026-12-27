# Fork 修改说明与第三方署名

2026 年 12 月 12 日，shanpi990 发布 HexKit 鲸鲸评分版 v4。该版本独立维护，未获上游项目或游戏厂商背书。

## 基线与主要修改

- 原项目为 [kupakupar/HexKit](https://github.com/kupakupar/HexKit)，基于 [v2026.11.27.1 · 701ca13](https://github.com/kupakupar/HexKit/commit/701ca13eb9ae4d204fb1135f1aa26f35326fb688)。原版说明保存在 README.upstream.md，原代码许可见 [LICENSE](LICENSE)。
- 在 whale*.go 和 whale.json 中加入同模式战绩查询、评分、文案配对、发送前校验和防重复逻辑。通过 gui、lcu 和 main 相关文件接入选人面板、托盘开关和会话生命周期。
- 修改 augocr、auground、augtrack、augrec、augthink_view 和局内界面等文件，支持三卡与四卡布局、刷新识别及估值，补充回归测试。四卡布局已用 2560×1440 实战截图离线回放，其他分辨率和实战交互仍需验证。
- 独立存放鲸鲸版设置，关闭原版程序自替换。更新内置推荐库和强化符文图标，保留上游数据验签。内置库日期为 2026-12-11，版本 16.24，其中强化符文胜率沿用 16.23 统计。

## Sona 与文案

- 战绩服务适配、评分和播报逻辑参考并移植自 [WJZ-P/sona](https://github.com/WJZ-P/sona) 的 1122 修改版，包括 player-strength-score.ts、features.ts 及国服查询逻辑。移植部分适用 AGPL-3.0，见 [LICENSE-Sona](LICENSE-Sona)。本仓库提供此合并版本的源码与构建方法。
- 鲸鲸文案沿用 1026 配置，部分题材参考 [01Virex/dsh-status-rotator 的示例词库](https://github.com/01Virex/dsh-status-rotator/blob/main/config.example.json)，经改写用于选人场景。保留 [MIT 许可与版权声明](LICENSE-chat)。

## 上游数据

英雄、装备和符文等基础数据来自 Riot Data Dragon 与 CommunityDragon。胜率、档位及出装数据来源包括 aramgg.com、arammeta.com、Blitz 和 OP.GG。社区组合数据来自 [arammayhem.com](https://arammayhem.com)，按 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) 使用。完整来源见[原项目说明](README.upstream.md)。

## v4.1 修改记录

本次由 shanpi990 在鲸鲸版 v4 基础上增加选人全池胜率分享、队伍轮换、局内推荐热键、离线按键自测和本机文案回看。修改涉及 gui.go、gui_panel.go、lcu.go、lcufeat.go 和 main.go，局内按键与推荐文案见 whale_end.go 和 whale_share.go 及对应测试。原有署名和许可继续保留。
