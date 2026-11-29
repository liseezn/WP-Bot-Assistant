# ADR-0008 许可证选择（提议中）

**状态：提议中｜日期：2026-11-29｜决策者：项目 Owner（待确认）**

## 状态

提议中，**尚未生效**。在 Owner 明确确认前：

- 仓库不添加 `LICENSE` 文件；
- 插件 header 与 `readme.txt` 不声明许可证；
- 文档与代码按「保留所有权利」对待，不对外授予分发许可。

本 ADR 只记录建议方案与取舍，不构成法律意见。

## 背景

- 仓库当前为私有仓库，尚无 `LICENSE`。`CONTRIBUTING.md` 已把许可证列为「需 Owner 确认」事项。
- WordPress 核心采用 GPLv2 或更高版本；WordPress 生态的插件通常使用 GPLv2+，这是社区惯例，也是许多站点的合规预期。
- 项目计划引入社区 iLink SDK（Phase 0 验证）与第三方 AI 服务。SDK 的许可证会直接影响整体分发方式：若 SDK 与 GPL 不兼容，不能把 SDK 代码与插件/Relay 链接分发。
- 代码与文档同仓（[ADR-0005](0005-doc-status-labels-and-single-repo.md)），若只对代码授权，文档与 `docs/openapi` 等契约文件的分发条件也要单独说明。

## 建议决策（待确认）

1. 代码与文档统一采用 **GPL-2.0-or-later**，仓库根目录添加 GPL-2.0 全文，插件 header 写 `License: GPL-2.0-or-later`、`License URI: https://www.gnu.org/licenses/gpl-2.0.html`。
2. 第三方 SDK 不进入本仓库，Phase 0 通过进程内接口或独立可执行文件隔离；其许可证与分发条件单独登记在验证报告，不与本仓库许可证混同。
3. 若 Owner 决定仅供私有自用、不分发：可暂不声明许可证，但一旦对外发布插件包或在公开仓库开源，必须先完成本 ADR 的确认，禁止「默认继承」。
4. 贡献者提交（CONTRIBUTING 中的 DCO/CLA 机制）与许可证绑定：若采用 GPL-2.0-or-later，需要在贡献指南写明「提交即同意以同许可证分发」，或引入 DCO 声明。

## 后果

**若采用 GPL-2.0-or-later（建议）**

- 正面：与 WordPress 生态一致，站点管理员接受度高；插件可被二次开发与分发；与 WP 核心的 GPL 义务一致，减少合规摩擦。
- 负面：GPL 的传染性要求衍生作品同样以 GPL 分发，若未来想提供闭源托管版或商业版，需要额外架构隔离；SDK 若与 GPL 不兼容，只能在独立进程/独立许可证边界使用。

**若保持私有（保留所有权利）**

- 正面：无对外义务，SDK 选择不受 GPL 兼容性约束，商业化路径最灵活。
- 负面：用户无法自行审计与二次开发；社区协作与反馈受限；对外分发前仍需重新决策，届时可能已积累第三方代码，返工成本更高。

## 替代方案与取舍

| 方案 | 优点 | 代价 | 结论 |
|---|---|---|---|
| GPL-2.0-or-later | 与 WordPress 生态一致，合规摩擦最小 | 传染性；闭源商业化需隔离 | 建议（待确认） |
| MIT | 宽松、易被第三方采用 | 与 WP 生态惯例不一致；插件分发时用户可能预期 GPL；对上游 GPL 代码的兼容性需逐项核对 | 备选 |
| Apache-2.0 | 专利条款清晰 | 与 GPLv2 存在兼容性问题，WP 生态少见 | 不推荐 |
| 私有（保留所有权利） | 最灵活，无对外义务 | 不可协作、不可分发；对外发布前仍需补做决策 | 当前默认状态 |

## 后续动作

- [ ] Owner 确认许可证（建议 GPL-2.0-or-later）。
- [ ] 确认后：添加 `LICENSE` 全文、更新插件 header 与 `readme.txt`、更新 `CONTRIBUTING.md` 第 9 节与 [文档索引](../README.md) 的待补清单。
- [ ] Phase 0 中把所选 SDK 的许可证与分发影响写入验证报告（见 [iLink 验证方案](../ilink-verification-plan.md) 与 [报告模板](../ilink-report-template.md)）。
- [ ] 若采用 GPL：在 `CONTRIBUTING.md` 增加贡献许可声明（DCO）。

## 相关文档

- [贡献指南](../../CONTRIBUTING.md)：许可证与贡献许可说明
- [项目定义](../project.md)：分发与交付边界
- [iLink 验证方案](../ilink-verification-plan.md)：SDK 许可证审查步骤
- [ADR-0005](0005-doc-status-labels-and-single-repo.md)：代码与文档同仓
- [ADR-0007](0007-engineering-baseline.md)：依赖引入门槛（含许可证）
