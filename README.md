# Cage Dev · 笼子二开版

Cage Dev 把 Mac 上的隔离开发环境和手机工作台连在一起。你可以在电脑上打开项目，把安卓手机与它配对，然后在手机上接着看同一段命令行对话、补发项目附件、查看工具请求或使用终端。项目和会话由配对的主机承载，手机可以切换网络后再接回去。

本仓库由 [PiPiGaui](https://github.com/PiPiGaui) 维护，收录桌面端、移动端、主机服务和可自建的配对中继。安卓安装包通过独立的发行仓库提供。[安卓下载页](https://pipigaui.github.io/Cage-Dev-Releases/) · [APK 与版本记录](https://github.com/PiPiGaui/Cage-Dev-Releases/releases)

## 这一版改了什么

| 部分 | 二开内容 |
| --- | --- |
| 桌面端与主机工作台 | 在桌面工作台管理 USB 设备和项目共享。手机可以在配对授权范围内使用主机工具；从电脑选择的项目文件也能添加到当前会话。 |
| 手机工作台 | 调整了会话列表、消息队列、输入栏和折叠屏布局。可以选择项目目录、切换会话设置、查看和折叠 Markdown 文档、预览本地 PDF，并在手机端使用终端。 |
| 断线恢复 | 手机切换 Wi-Fi 或移动网络时会取消旧连接，重新连接后按原请求编号核对消息是否送达，保留未发送的草稿和队列。 |
| 安卓更新 | 使用独立包名 `com.ruanyoutech.cage.mobile`。从 dev.14 起可在应用内检查发行仓库的新版本，安装前校验下载文件和签名。本次源码中的安卓构建号为 17。 |

## 中继服务

已逐目录对比上游正式版 `v0.2.2`（`9f599530`）。本版沿用该版本的中继入口 `cmd/cage-relay/`、转发实现 `internal/relay/` 和部署模板 `deploy/relay/`，三处源码均相同。手机切网、重新拨号和会话恢复的改动在客户端和主机连接层。

电脑和手机分别向中继建立出站 WebSocket 连接。中继负责配对房间并转发数据，设备双方通过内层双向 TLS 校验身份。自建中继的配置示例、启动命令和配对方法见[中继部署说明](deploy/relay/README.md)。

## 从源码构建

在仓库根目录运行。Mac 桌面构建使用 Go、Node.js 与 npm、uv 和 Xcode 工具链；Android 构建还需要 JDK、Android SDK 和 NDK。首次构建会下载工具和依赖。

```sh
# macOS 桌面二开版
bash scripts/build-app.sh --local-edition

# Android ARM64 开发包
bash mobile/build.sh android

# 单独构建配对中继
go build -o cage-relay ./cmd/cage-relay
```

桌面应用默认生成在 `_output/Cage.app`，Android 构建产物在 `mobile/.build/android/`。iOS 工程也包含在 `mobile/ios/`，模拟器构建入口为 `bash mobile/build.sh ios`。Android 正式签名、iOS 构建和设备配对见[移动端说明](mobile/README.md)。

## 源码位置

| 目录 | 内容 |
| --- | --- |
| `desktop/`、`cmd/cage/` | macOS 原生应用和主程序 |
| `internal/workbench/`、`internal/mobilelink/` | 主机工作台、工具授权和移动连接 |
| `ui/src/`、`ui/src/mobile-cli/` | 桌面工作台及手机会话界面 |
| `mobile/` | Android、iOS 客户端和 Go 移动绑定 |
| `cmd/cage-relay/`、`internal/relay/`、`deploy/relay/` | 中继程序、测试与自建部署模板 |

## 上游与许可

本项目基于 [Claude Cage v0.2.2](https://github.com/Lee-xeo/Claude-Cage/tree/v0.2.2)，其基础项目为 [agent-vm](https://github.com/sylvinus/agent-vm)。项目主许可证为 MIT，各内置第三方组件适用各自许可证。[LICENSE](LICENSE) · [NOTICE](NOTICE) · [第三方许可证](THIRD_PARTY_LICENSES)
