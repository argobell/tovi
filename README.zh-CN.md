<p align="center">
  <img src="assets/mikan.gif" width="128" height="128" alt="橘子狐 Mikan 按下掌上终端的按钮，看到绿色对勾后开心地跳起来">
</p>

<h1 align="center">Tovi</h1>
<p align="center">
  <strong>从想法到代码。</strong><br>
  用 Go 编写的轻量终端编程助手。
</p>

<p align="center">
  <a href="#快速开始">快速开始</a>
  · <a href="#go-sdk">Go SDK</a>
  · <a href="https://github.com/argobell/tovi/issues/1">路线图</a>
  · <a href="notes/">开发笔记</a>
  · <a href="README.md">English</a>
</p>

Tovi 可以读取文件、修改代码和执行命令。你可以在终端里连续对话，也可以通过管道传入上下文，获取一次回复。

```sh
git diff | tovi --no-tools "写一条提交信息"
```

## 快速开始

使用 Go 1.27.5 或更高版本安装。

```sh
go install github.com/argobell/tovi@latest
```

也可以从 [GitHub Releases](https://github.com/argobell/tovi/releases) 下载适用于 macOS、Linux 或 Windows 的可执行文件。

Tovi 支持 OpenAI 和 DeepSeek。以 DeepSeek 为例，先在终端设置 `DEEPSEEK_API_KEY`，然后进入项目目录运行以下命令。
默认情况下，Tovi 可以直接读写文件、执行 Bash 命令，无需确认。

```sh
export TOVI_PROVIDER=deepseek
export TOVI_MODEL=deepseek-flash

tovi --tools read "解释这个项目的工作原理"
```

启动后会立即发送第一条消息，你可以在同一会话中追问。直接运行 `tovi` 可以从空白编辑器开始。

## 用法

在[交互终端](notes/14a-tui-foundation.md)中，按 Enter 发送，Shift+Enter 或 Ctrl+J 换行，Esc 中断当前任务。任务结束且输入为空时，按 Ctrl+D 退出。

[回复会逐步显示](notes/14b-conversation.md)。用滚轮或 PageUp、PageDown 翻阅对话，按 Ctrl+End 回到最新内容。点击思考区的箭头或标题可单独展开或折叠该条思考，按 Ctrl+T 可一次切换全部。底栏显示本次会话累计的输入和输出 Token 数。

点击[工具摘要](notes/14c-tool-rendering.md)可查看该次调用的结果，按 Ctrl+O 可展开或折叠全部工具详情。命令运行时显示最后五行输出，失败时保留最后十行。

任务执行时，按 Enter [调整下一轮的方向](notes/14d-agent-control.md)，按 Alt+Enter 追加后续任务。Esc 中断后，未处理的消息会保留。清空输入框后按 Enter 继续，或按 Alt+↑ 取回消息再编辑。按 Ctrl+/ 查看快捷键。

使用 `-p` 单次执行。通过管道传入内容或重定向输出时，也只执行一次。

```sh
tovi -p --tools read "项目在哪里处理身份验证？"
```

允许读取和编辑已有文件。

```sh
tovi -p --tools read,edit "修正 README.md 中的错别字"
```

通过管道传入测试输出，禁用所有工具，让 Tovi 分析失败原因。

```sh
go test ./... 2>&1 | tovi --no-tools "解释测试失败的原因"
```

使用 `--mode text` 获取最终回答，或使用 `--mode json` 实时输出包含工具调用和结果的 [JSONL 事件流](notes/12-print-rendering.md)。

```sh
tovi --mode json --tools read "解释这个项目的工作原理" > events.jsonl
```

事件日志可能包含输入、模型返回的思考内容、文件正文和图片。分享前请检查内容。运行 `tovi --help` 查看所有选项。

通过 [RPC 模式](notes/13a-rpc-foundation.md)，其他程序可以在同一会话中连续提问，还可以[调整下一轮的方向、追加任务或在取消后继续执行](notes/13b-rpc-agent-control.md)。

```sh
tovi --mode rpc --tools read
```

## Go SDK

在已有的 Go 模块中添加 Tovi。

```sh
go get github.com/argobell/tovi
```

这个 Agent 通过兼容 OpenAI 的接口调用 DeepSeek，只启用 `read` 工具。设置好 `DEEPSEEK_API_KEY` 后，将示例保存为 `main.go`，在包含 `README.md` 的目录中运行 `go run main.go`。

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/argobell/tovi/agent"
	"github.com/argobell/tovi/ai"
	"github.com/argobell/tovi/coding/tools"
)

func main() {
	cfg, err := ai.DeepSeekConfigFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	a := agent.New(agent.Config{
		Provider: ai.NewOpenAI(cfg, nil),
		Model:    ai.Model{Provider: "deepseek", ID: "deepseek-flash"},
		Tools:    []agent.Tool{tools.Read(".")},
	})

	prompt := ai.Text("阅读 README.md，概括这个项目的用途。")
	reply, err := a.Prompt(context.Background(), prompt)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(reply.Text())
}
```

了解如何[订阅事件和保留对话历史](notes/04-agent.md)，以及如何[选择工具](notes/05-coding-tools.md)。

## 许可证

Tovi 的代码和文档采用 [MIT 许可证](LICENSE)。
[Mikan 美术作品](assets/mikan.gif) 不在此授权范围内。© 2026 argobell，保留所有权利。
