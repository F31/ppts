# PPTS 0.6.4

发行包拆成核心包与完整包两种形态。核心包约 13 MB，完整包约 69 MB。

本次只改发行打包与安装脚本，不改产品代码。v0.6.3 的二进制行为与本版一致，已有成品无需重新导出。

## 下载哪个包

| 包名 | 体积 | ffmpeg/ffprobe | 适用 |
|---|---|---|---|
| `ppts-0.6.4-linux-amd64.tar.gz` | 69 MB | 随包静态构建（带 libass） | 开箱即用、离线部署、版本锁定 |
| `ppts-0.6.4-linux-amd64-core.tar.gz` | 13 MB | 由安装脚本装系统依赖 | 常规在线部署，包体最小化 |

两个包都带 `.sha256` 校验文件，内含相同的 `ppts` 二进制（内嵌前端与迁移）。

## 核心包的安装前提

核心包不含 ffmpeg/ffprobe。安装脚本会做两件事：

1. 从系统 PATH 探测 `ffmpeg` 与 `ffprobe`，缺失时报错并给出安装命令：
   - Debian/Ubuntu：`sudo apt-get install -y ffmpeg`
   - RHEL/Fedora：`sudo dnf install -y ffmpeg`
2. 校验系统 ffmpeg 带 `subtitles` 滤镜（libass）。缺失会明确报错并建议改用完整包——不会静默产出无字幕视频。

ppts 运行时通过 PATH 或 `PPTS_FFMPEG` 定位 ffmpeg，两种包行为一致。

## 构建

```bash
scripts/package.sh 0.6.4              # 默认 both，一次产出两个包
PACKAGE_VARIANT=core scripts/package.sh 0.6.4   # 只出核心包
SKIP_GO=1 scripts/package.sh 0.6.4    # 二进制已就位时跳过 Go 构建（跨平台打包）
```

## 回滚

直接用 v0.6.3 的二进制或完整包替换即可。本次未改产品代码与数据模型，无需数据库迁移。
