// Package migrations 以 embed.FS 形式提供只向前的版本化 SQL 迁移文件。
//
// 迁移文件（NNNN_name.sql）位于 relay/migrations/ 下，是迁移的权威版本；
// 文档镜像见 docs/sql/。
//
// 为什么这里有一个 Go 文件：Go 的 embed 只能引用包目录内的文件，不能使用 "../"，
// 因此在同一目录放一个最小包，把文件树暴露给 internal/store 的迁移器。
// 文件仍按目录约定放置，迁移器只读取 *.sql。
package migrations

import "embed"

// FS 内嵌全部迁移脚本。文件名规则 NNNN_name.sql，迁移器按数字版本升序执行。
//
//go:embed *.sql
var FS embed.FS
