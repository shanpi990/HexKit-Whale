# HexKit 鲸鲸评分版 v4

这是 [kupakupar/HexKit](https://github.com/kupakupar/HexKit) 的**非官方 Fork 修改版**，由 [shanpi990](https://github.com/shanpi990) 基于 [v2026.11.27.1](https://github.com/kupakupar/HexKit/tree/701ca13eb9ae4d204fb1135f1aa26f35326fb688) 维护。适用于 Windows x64 国服《英雄联盟》海克斯大乱斗。

[下载 Windows 版](https://github.com/shanpi990/HexKit-Whale/releases/tag/whale-v4.0.0) · [使用与排查](WHALE.md) · [修改记录与来源](NOTICE.md) · [原版说明](README.upstream.md)

## 相对原版的修改

| 场景 | 鲸鲸版的变化 |
| --- | --- |
| 选人 | 保留英雄强度、装备与强化符文推荐。新增五个楼层的近期同模式胜率、KD、有效场次和综合评分。 |
| 查询战绩 | 将 Sona 修改版的评分逻辑移植到 Go。优先查询国服当前大区的战绩服务，缺少记录时再查客户端本地接口。无需另开 Sona。 |
| 队伍聊天 | 可以先在本机预览。**首次使用默认关闭自动发言**，手动开启并确认后才会尝试发送。有效战绩不足两人时跳过。 |
| 局内选卡 | 新增四选一布局识别，保留三选一。按卡片位置显示估计胜率，刷新后重新识别，空间不足时保留卡面标注。 |
| 更新 | 使用独立配置目录，继续接收上游签名推荐库。程序本身需从本仓库的 Releases 手动更新。 |

## 快速开始

1. 下载发行页里的 `HexKit-Whale-v4.zip` 并解压。若原版或旧版仍在运行，先从系统托盘退出。
2. 运行 `HexKit-Whale-v4.exe`。进入选人界面后，点击「鲸鲸评分」查看本局预览。旧版鲸鲸用户请先检查托盘中沿用的自动发言设置。
3. 局内建议使用无边框窗口并安装 Windows 简体中文 OCR 组件。若未出现标注，在选卡界面按 F8 可手动识别并保存排查截图。

> [!WARNING]
> 这是第三方修改版，未经腾讯或 Riot Games 认证。请阅读[上游关于强化符文胜率展示的政策风险提示](README.upstream.md)，并自行评估使用风险。评分仅供娱乐，自动发言会把报告发到队伍选人频道。请尊重其他玩家，分享日志或截图前先移除个人信息。

## 从源码构建

在 Windows x64 安装 Go 1.25.3 或更高版本，在仓库根目录运行以下命令。

```powershell
go test ./...
go build -buildvcs=false -trimpath -ldflags "-H windowsgui -s -w" -o HexKit-Whale-v4.exe .
```

## 致谢与许可

感谢 [kupakupar/HexKit](https://github.com/kupakupar/HexKit) 和 [WJZ-P/sona](https://github.com/WJZ-P/sona)。HexKit 原代码采用 [GPL-3.0](LICENSE)，Sona 移植部分采用 [AGPL-3.0](LICENSE-Sona)。文案题材、数据来源及其他署名见 [NOTICE.md](NOTICE.md)。社区组合数据来自 [arammayhem.com](https://arammayhem.com)，按 [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) 使用。
