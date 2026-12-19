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
  · <a href="README.md">English</a>
</p>

## 开发状态

[核心类型与事件](notes/01-core-types-and-events.md)已支持表示图文消息、工具调用、工具结果和 Agent 事件。[模型提供商层](notes/02-ai-provider-layer.md)已支持 OpenAI 兼容的 Chat Completions 流式响应，开发笔记提供了离线示例。CLI 目前支持查看帮助和版本信息。

## 从源码构建

在仓库根目录使用 Go 1.27.5 或更高版本构建并运行 Tovi。

```sh
go build -o bin/ .
./bin/tovi --help
./bin/tovi --version
```

Windows 用户请运行 `bin\tovi.exe`。命令行设计和测试方法见[项目基础开发笔记](notes/00-project-foundation.md)。

## 致谢

Tovi 将用 Go 重新实现 [Tau](https://github.com/huggingface/tau)，沿用 [Pi](https://github.com/badlogic/pi-mono) 将智能体核心与终端界面分开的设计。
