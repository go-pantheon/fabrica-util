# 开发检查

## 提交和 CI

使用支持配置钩子的 Git 2.56 或更新版本，准备 Bun 1.3.11、DevNorm 2.0.1、Gitleaks 8.30.1 和 Commitizen 4.21.1。Go 模块另需 go-licenses v2.0.1。各仓单独安装，子模块也需在自己的根目录安装。先运行 `dn audit` 核对已有钩子。如果之前安装过本项目的 pre-commit 框架，可用 `pre-commit uninstall -t pre-commit` 卸载。遇到其他自定义钩子时先确认用途。

```sh
python3 -B tools/quality.py install
dn audit
```

安装仅写入本仓本地配置及钩子。移动工具目录或重新克隆后需重装。提交前检查暂存快照、空白、文本末尾换行和敏感信息，提交消息由 Commitizen 校验。推送前运行 DevNorm 推送门。修改 go.mod、go.sum 或依赖指针时还会检查依赖许可证。工具或依赖缺失会中止检查。IDE 启动 Git 时也应继承命令行工具的 PATH，供 DevNorm 独立钩子使用。

CI 对所有推送和 PR 运行。以 HEAD 和 PR 目标提交或推送前提交的共同祖先为基线，运行 `dn guard tests`、`dn gate integrate` 和区间检查。可在干净工作区用 `python3 -B tools/quality.py ci main` 重放区间检查。库的独立归档检查请将 FABRICA_ROOT 设为包含同级依赖的父目录。
