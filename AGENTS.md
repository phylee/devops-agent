# Git 提交规范

- 仅在明确要求时提交。推送需单独明确授权。
- 按功能拆分提交，每次提交只做一件事。
- 提交信息使用英文，遵循 Conventional Commits，标题格式为 `<type>(<scope>): <summary>`。
  - `type` 常用 `feat`、`fix`、`refactor`、`perf`、`docs`、`test`、`build`、`ci`、`chore`。
  - `scope` 为模块名，可省略（连同括号）。
  - `summary` 以小写动词原形开头，末尾不加句号。

示例：`fix(chat): prevent delayed updates during streaming`
