# Go 消息目录

使用 [go-i18n v2](https://github.com/nicksnyder/go-i18n) 读取通用目录 `locales/{en,zh-CN,zh-TW,ja,ko}.json` 以及各主题子目录 `locales/<topic>/{en,zh-CN,zh-TW,ja,ko}.json`。所有 JSON 文件由 `go:embed` 编入二进制，并在初始化时合并到同一个 bundle，运行时不依赖外部翻译文件。

业务代码调用 `config.Text("message.id", args...)`；包内的 `t` 和错误构造函数仅做转发。语言选择由 `config.ResolveLanguage` 管理：CLI > 配置 > 环境变量，默认中文。公开配置值和 `--lang` 使用 `cn` / `tw` / `en` / `ja` / `ko`；`cn` 在目录层映射为标准语言标签 `zh-CN`，`tw` 映射为 `zh-TW`，`ja` 映射为 `ja`，`ko` 映射为 `ko`。显式指定语言的场景调用 `i18n.Text(lang, id, args...)`，不修改全局语言状态。

## 修改与新增

1. 按业务归属在对应目录（通用 `locales/` 或主题子目录 `locales/<topic>/`）的五份 JSON（`en.json`、`zh-CN.json`、`zh-TW.json`、`ja.json`、`ko.json`）中添加相同的语义 ID；新增主题目录时须同步登记到 `i18n.go` 的 `catalogFiles` 与 `i18n_test.go` 的 `testCatalogFiles`。已有共用消息可直接复用；修改文案时保持 ID 不变，不需要修改 Go 调用点。
2. 插值使用 `{{.V0}}`、`{{.V1}}` 等，按调用参数顺序编号。五种语言可调整占位符顺序，但参数集合必须一致。需要数字或引号格式时使用 `{{printf "%d" .V0}}` / `{{printf "%q" .V0}}`。不要把变量先拼入翻译文本。
3. 用 `config.Text("message.id", value)` 获取文本。变量中的花括号、百分号和 HTML 字符保持原样，不会再次解释为模板或转义为 HTML。
4. 运行 `go test ./internal/i18n`（或 `go test ./...`）。目录测试检查五语键一致性、重复 ID、模板解析、参数集合以及全平台源码中的静态调用参数；不断言 TUI 配色或排版。

例如，`launch.prompt.resume_head` 的英文为 `Resume Kanban task {{.V0}}.`，调用 `config.Text("launch.prompt.resume_head", taskID)` 即可。

空 ID 返回空字符串；缺失 ID 或模板执行错误返回 ID，避免错误展示路径 panic。内嵌目录解析失败属于构建产物缺陷，初始化时显式失败。

## 边界

- Go 中的简中、繁中、英、日、韩五语界面文案、提示与可展示错误集中在此目录；命令帮助由 `rules/snippets/commands/` 的英文契约生成，不进入此目录；测试保留独立的预期文案。
- Agent 启动/继续/接管提示词也在目录中。会话反查兼容已保存的历史会话，修改 `launch.prompt.*_head` 时须考虑兼容性。
- `process` 的任务文件短指令和清理附言保持固定语言，避免改变共用任务文件协议；文本同样存入目录。`doctor` 配置修复结果按磁盘配置语言输出。
- 卡片字段、Markdown 卡片模板和解析正则属于持久化格式，不随界面语言翻译。审核协议、命令标识、外部工具诊断和代码注释也不属于界面翻译。
