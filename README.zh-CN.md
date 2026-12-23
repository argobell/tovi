<p align="center">
  <img src="assets/mikan.gif" width="128" height="128" alt="橘子狐 Mikan 按下掌上终端的按钮，看到绿色对勾后开心地跳起来">
</p>

<h1 align="center">Tovi</h1>
<p align="center">
  <strong>从想法到代码。</strong><br>
  用 Go 编写的轻量终端编程助手。
</p>

<p align="center">
  <a href="https://github.com/argobell/tovi/issues/1">路线图</a>
  · <a href="notes/">开发笔记</a>
  · <a href="README.md">English</a>
</p>

## 快速开始

需要 Go 1.27.5 或更高版本。设置 `DEEPSEEK_API_KEY` 后，在仓库根目录运行以下命令。

```sh
export TOVI_PROVIDER=deepseek
export TOVI_MODEL=deepseek-flash
go run . -p --tools read "解释这个项目"
git diff | go run . --no-tools "审查这些修改"
```

Tovi 只输出最终回答。默认情况下，Agent 可以直接读写文件、执行 Bash 命令，无需确认。

OpenAI 配置和工具选择见 [Print 模式](notes/06-print-mode-cli.md)。运行 `make help` 查看构建和测试命令。

## 致谢

Tovi 是 [Tau](https://github.com/huggingface/tau) 的 Go 实现，架构设计参考了 [Pi](https://github.com/badlogic/pi-mono)。
