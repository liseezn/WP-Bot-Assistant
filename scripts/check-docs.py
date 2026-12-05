#!/usr/bin/env python3
"""WP Bot Assistant 文档一致性检查。

只依赖 Python 标准库，便于在任意环境与 CI 中运行：

    python3 scripts/check-docs.py          # 检查仓库文档
    python3 scripts/check-docs.py -v       # 输出每项检查的细节

检查项：
  1. 文档头（标题 + 版本/状态元数据行）与文本卫生（行尾空白、结尾换行、emoji）
  2. 相对链接可解析（不检查外链与锚点）
  3. 错误码引用均已在 docs/error-codes.md 登记
  4. API 参考的端点表与 OpenAPI 路径/方法一致
  5. AI 工具注册表与工具章节、插件端点一致
  6. OpenAPI 文件可解析、$ref 可解析、operationId 唯一
  7. 初始 DDL 可在 SQLite 中执行，表名与数据库设计一致
  8. 每篇 Markdown 都被其他文档引用（防止孤儿文档）
  9. 部署/开发文档中的配置项均在配置参考中登记
  10. 文档 DDL 镜像与 relay 迁移文件的 SQL 语句一致（防止漂移）

退出码：0 全部通过；1 存在错误。
"""

from __future__ import annotations

import argparse
import re
import sqlite3
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

ERROR_CODE_DOMAINS = (
    "CHANNEL", "AUTH", "PERM", "CONFIRM", "TASK", "DEDUP",
    "SITE", "WP", "AI", "INPUT", "RATE", "INTERNAL", "CFG",
)
ERROR_CODE_RE = re.compile(
    r"\b(?:" + "|".join(ERROR_CODE_DOMAINS) + r")_[A-Z0-9_]+\b"
)
CONFIG_RE = re.compile(r"\b(?:APP|LOG|HTTP|DB|ILINK|AI|WP|SSRF|CONFIRMATION|TASK|DEDUP|CONVERSATION|AUDIT|RATE_LIMIT|METRICS)_[A-Z0-9_]+\b")
LINK_RE = re.compile(r"\[[^\]]*\]\(([^)]+)\)")
FENCE_RE = re.compile(r"^(```|~~~)")

ERRORS: list[str] = []
WARNINGS: list[str] = []


def err(message: str) -> None:
    ERRORS.append(message)


def warn(message: str) -> None:
    WARNINGS.append(message)


def rel(path: Path) -> str:
    return path.relative_to(ROOT).as_posix()


def markdown_files() -> list[Path]:
    files = sorted(ROOT.glob("*.md")) + sorted(ROOT.glob("docs/**/*.md"))
    return [p for p in files if ".git" not in p.parts]


def read(path: Path) -> str:
    return path.read_text(encoding="utf-8")


def strip_fenced_blocks(text: str) -> str:
    out, inside = [], False
    for line in text.splitlines():
        if FENCE_RE.match(line.strip()):
            inside = not inside
            continue
        if not inside:
            out.append(line)
    return "\n".join(out)


# --------------------------------------------------------------------------
# 最小 YAML 子集解析器（仅覆盖本仓库 OpenAPI 文件用到的语法）
# --------------------------------------------------------------------------
class YamlError(Exception):
    pass


def _strip_comment(line: str) -> str:
    buf, quote = [], ""
    for ch in line:
        if quote:
            buf.append(ch)
            if ch == quote:
                quote = ""
            continue
        if ch in "\"'":
            quote = ch
            buf.append(ch)
            continue
        if ch == "#" and (not buf or buf[-1] in " \t"):
            break
        buf.append(ch)
    return "".join(buf).rstrip()


def _split_key(text: str) -> tuple[str, str]:
    quote = ""
    for idx, ch in enumerate(text):
        if quote:
            if ch == quote:
                quote = ""
            continue
        if ch in "\"'":
            quote = ch
            continue
        if ch == ":" and (idx + 1 == len(text) or text[idx + 1] in " \t"):
            key = text[:idx].strip().strip("\"'")
            return key, text[idx + 1:].strip()
    raise YamlError(f"缺少冒号: {text!r}")


def _scalar(text: str):
    text = text.strip()
    if text == "" or text in ("~", "null", "Null", "NULL"):
        return None
    if text in ("{}",):
        return {}
    if text in ("[]",):
        return []
    if text.startswith("[") and text.endswith("]"):
        inner = text[1:-1].strip()
        if not inner:
            return []
        return [_scalar(part) for part in _split_flow(inner)]
    if text.startswith("{") and text.endswith("}") and text != "{}":
        out = {}
        for part in _split_flow(text[1:-1]):
            key, _, value = part.partition(":")
            out[key.strip().strip("\"'")] = _scalar(value)
        return out
    if len(text) >= 2 and text[0] == text[-1] and text[0] in "\"'":
        return text[1:-1]
    lowered = text.lower()
    if lowered == "true":
        return True
    if lowered == "false":
        return False
    if re.fullmatch(r"-?\d+", text):
        return int(text)
    if re.fullmatch(r"-?\d+\.\d+", text):
        return float(text)
    return text


def _split_flow(text: str) -> list[str]:
    parts, buf, quote, depth = [], [], "", 0
    for ch in text:
        if quote:
            buf.append(ch)
            if ch == quote:
                quote = ""
            continue
        if ch in "\"'":
            quote = ch
            buf.append(ch)
            continue
        if ch in "[{":
            depth += 1
        elif ch in "]}":
            depth -= 1
        if ch == "," and depth == 0:
            parts.append("".join(buf).strip())
            buf = []
            continue
        buf.append(ch)
    if "".join(buf).strip():
        parts.append("".join(buf).strip())
    return parts


def parse_yaml(text: str):
    tokens: list[tuple[int, str, int]] = []
    for lineno, raw in enumerate(text.splitlines(), 1):
        if "\t" in raw[: len(raw) - len(raw.lstrip())]:
            raise YamlError(f"第 {lineno} 行使用了制表符缩进")
        stripped = _strip_comment(raw)
        if not stripped.strip():
            continue
        indent = len(stripped) - len(stripped.lstrip(" "))
        tokens.append((indent, stripped.strip(), lineno))
    if not tokens:
        return None
    value, index = _parse_node(tokens, 0, tokens[0][0])
    if index != len(tokens):
        raise YamlError(f"第 {tokens[index][2]} 行无法解析（缩进不一致）")
    return value


def _parse_node(tokens, i, indent):
    if tokens[i][1].startswith("-"):
        return _parse_seq(tokens, i, indent)
    return _parse_map(tokens, i, indent)


def _parse_seq(tokens, i, indent):
    items = []
    while i < len(tokens) and tokens[i][0] == indent and tokens[i][1].startswith("-"):
        rest = tokens[i][1][1:].lstrip()
        item_indent = indent + 2
        if rest == "":
            if i + 1 < len(tokens) and tokens[i + 1][0] > indent:
                item, i = _parse_node(tokens, i + 1, tokens[i + 1][0])
            else:
                item, i = None, i + 1
        elif ":" in rest and not rest.startswith(("http://", "https://")):
            tokens[i] = (item_indent, rest, tokens[i][2])
            item, i = _parse_map(tokens, i, item_indent)
        else:
            item, i = _scalar(rest), i + 1
        items.append(item)
    return items, i


def _parse_map(tokens, i, indent):
    mapping = {}
    while i < len(tokens) and tokens[i][0] == indent and not tokens[i][1].startswith("-"):
        key, rest = _split_key(tokens[i][1])
        if key in mapping:
            raise YamlError(f"第 {tokens[i][2]} 行重复键: {key}")
        if rest == "":
            if i + 1 < len(tokens) and tokens[i + 1][0] > indent:
                mapping[key], i = _parse_node(tokens, i + 1, tokens[i + 1][0])
            else:
                mapping[key], i = None, i + 1
        elif rest in ("|", ">", "|-", ">-", "|+", ">+"):
            j = i + 1
            buf = []
            while j < len(tokens) and tokens[j][0] > indent:
                buf.append(tokens[j][1])
                j += 1
            mapping[key], i = "\n".join(buf), j
        else:
            mapping[key], i = _scalar(rest), i + 1
    return mapping, i


# --------------------------------------------------------------------------
# 各项检查
# --------------------------------------------------------------------------
def check_headers(files: list[Path]) -> None:
    for path in files:
        if path.name == "CHANGELOG.md":
            continue
        lines = [line for line in read(path).splitlines() if line.strip()]
        name = rel(path)
        if not lines or not lines[0].startswith("# "):
            err(f"{name}: 第一行必须是 `# 标题`")
            continue
        if len(lines) < 2:
            err(f"{name}: 缺少版本/状态元数据行")
            continue
        meta = lines[1].strip()
        if not (meta.startswith("**") and meta.endswith("**")) or "｜" not in meta:
            err(f"{name}: 标题后的元数据行必须形如 `**版本：x｜文档修订：YYYY-MM-DD｜状态：…**`")
            continue
        if "版本：" not in meta and "状态：" not in meta:
            err(f"{name}: 元数据行缺少 `版本：` 或 `状态：`")


def check_text_hygiene(files: list[Path]) -> None:
    emoji_re = re.compile("[\U0001F000-\U0001FAFF\u2600-\u27BF\uFE0F\u2B50\u2705\u274C]")
    for path in files:
        text = read(path)
        name = rel(path)
        for lineno, line in enumerate(text.splitlines(), 1):
            if line != line.rstrip():
                err(f"{name}:{lineno}: 行尾存在多余空白")
            if emoji_re.search(line):
                err(f"{name}:{lineno}: 文档不使用 emoji（发现 {emoji_re.search(line).group()!r}）")
        if not text.endswith("\n"):
            err(f"{name}: 文件必须以单个换行结尾")
        elif text.endswith("\n\n"):
            err(f"{name}: 文件末尾存在多余空行")


def check_adr() -> None:
    adr_dir = ROOT / "docs" / "adr"
    if not adr_dir.exists():
        return
    index = adr_dir / "README.md"
    index_text = read(index) if index.exists() else ""
    for path in sorted(adr_dir.glob("*.md")):
        if path.name == "README.md":
            continue
        name = rel(path)
        match = re.match(r"(\d{4})-", path.name)
        if not match:
            err(f"{name}: ADR 文件名必须为 NNNN-kebab-case-title.md")
            continue
        title = "\n".join(read(path).splitlines()[:3])
        title_match = re.search(r"^# ADR-(\d{4})\s", title, flags=re.MULTILINE)
        if not title_match:
            err(f"{name}: 第一行必须形如 `# ADR-NNNN 标题`")
        elif title_match.group(1) != match.group(1):
            err(f"{name}: 文件编号与标题编号不一致（{match.group(1)} vs {title_match.group(1)}）")
        if path.name not in index_text:
            err(f"{name}: 未在 docs/adr/README.md 索引中登记")


def check_links(files: list[Path]) -> None:
    for path in files:
        base = path.parent
        for target in LINK_RE.findall(read(path)):
            raw = target.strip()
            if raw.startswith(("http://", "https://", "mailto:", "#")):
                continue
            if raw.startswith("<") and raw.endswith(">"):
                raw = raw[1:-1]
            raw = raw.split("#", 1)[0]
            if not raw:
                continue
            if "{{" in raw or " " in raw:
                continue
            resolved = (base / raw).resolve()
            if not resolved.exists():
                err(f"{rel(path)}: 链接目标不存在 → {target}")


def catalog_error_codes() -> set[str]:
    path = ROOT / "docs" / "error-codes.md"
    if not path.exists():
        err("docs/error-codes.md 缺失")
        return set()
    return set(ERROR_CODE_RE.findall(read(path)))


def config_keys() -> set[str]:
    path = ROOT / "docs" / "config-reference.md"
    if not path.exists():
        return set()
    keys = set()
    for line in read(path).splitlines():
        if line.startswith("|"):
            cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
            if cells and re.fullmatch(r"`?[A-Z][A-Z0-9_]+`?", cells[0]):
                keys.add(cells[0].strip("`"))
    return keys


def check_error_codes(files: list[Path], catalog: set[str]) -> None:
    known_config = config_keys()
    for path in files:
        if path.name in ("error-codes.md", "config-reference.md", "CHANGELOG.md"):
            continue
        text = strip_fenced_blocks(read(path))
        for code in sorted(set(ERROR_CODE_RE.findall(text))):
            if code in catalog or code in known_config:
                continue
            err(f"{rel(path)}: 未登记的错误码 {code}（请在 docs/error-codes.md 登记）")


def api_reference_endpoints() -> dict[tuple[str, str], str]:
    path = ROOT / "docs" / "api-reference.md"
    endpoints: dict[tuple[str, str], str] = {}
    if not path.exists():
        err("docs/api-reference.md 缺失")
        return endpoints
    for line in read(path).splitlines():
        match = re.match(r"^\|\s*(GET|POST|PATCH|PUT|DELETE)\s*\|\s*`([^`]+)`\s*\|", line)
        if match:
            endpoints[(match.group(1), match.group(2))] = line
    return endpoints


def openapi_endpoints() -> dict[tuple[str, str], str]:
    spec = ROOT / "docs" / "openapi" / "wpbot-v1.yaml"
    result: dict[tuple[str, str], str] = {}
    if not spec.exists():
        err("docs/openapi/wpbot-v1.yaml 缺失")
        return result
    try:
        document = parse_yaml(read(spec))
    except YamlError as exc:
        err(f"OpenAPI YAML 解析失败: {exc}")
        return result
    if not isinstance(document, dict):
        err("OpenAPI 文件顶层必须是映射")
        return result
    paths = document.get("paths")
    if not isinstance(paths, dict):
        err("OpenAPI 缺少 paths")
        return result
    for route, operations in paths.items():
        if not isinstance(operations, dict):
            err(f"OpenAPI 路径 {route} 缺少操作定义")
            continue
        for method, operation in operations.items():
            if method in ("parameters", "summary", "description", "$ref"):
                continue
            result[(method.upper(), route)] = jsonish(operation)
    document["_parsed"] = True
    METRICS["openapi"] = document
    return result


def jsonish(value) -> str:
    if isinstance(value, dict):
        operation_id = value.get("operationId")
        return str(operation_id) if operation_id else ""
    return ""


METRICS: dict[str, object] = {}


def check_endpoints() -> None:
    documented = api_reference_endpoints()
    implemented = openapi_endpoints()
    if not documented or not implemented:
        return
    for key in sorted(set(documented) - set(implemented)):
        err(f"端点 {key[0]} {key[1]} 存在于 API 参考但不在 OpenAPI 中")
    for key in sorted(set(implemented) - set(documented)):
        err(f"端点 {key[0]} {key[1]} 存在于 OpenAPI 但不在 API 参考端点总览中")

    document = METRICS.get("openapi")
    if not isinstance(document, dict):
        return
    operation_ids = []
    for route, operations in document.get("paths", {}).items():
        for method, operation in operations.items():
            if method in ("parameters", "summary", "description", "$ref"):
                continue
            if not isinstance(operation, dict):
                continue
            operation_id = operation.get("operationId")
            if not operation_id:
                err(f"OpenAPI {method.upper()} {route} 缺少 operationId")
            else:
                operation_ids.append(operation_id)
    duplicates = {oid for oid in operation_ids if operation_ids.count(oid) > 1}
    for dup in sorted(duplicates):
        err(f"OpenAPI operationId 重复: {dup}")

    components = document.get("components", {})
    available = {
        "schemas": set((components.get("schemas") or {}).keys()),
        "responses": set((components.get("responses") or {}).keys()),
        "parameters": set((components.get("parameters") or {}).keys()),
        "headers": set((components.get("headers") or {}).keys()),
    }
    ref_re = re.compile(r"#/components/(schemas|responses|parameters|headers)/([A-Za-z0-9_.-]+)")
    for ref in ref_re.findall(read(ROOT / "docs" / "openapi" / "wpbot-v1.yaml")):
        kind, name = ref
        if name not in available.get(kind, set()):
            err(f"OpenAPI $ref 无法解析: #/components/{kind}/{name}")
    if not components.get("securitySchemes"):
        err("OpenAPI 缺少 securitySchemes")


def registry_tools(text: str) -> dict[str, str]:
    tools: dict[str, str] = {}
    for line in text.splitlines():
        match = re.match(r"^\|\s*`(wp_[a-z0-9_]+)`\s*\|([^|]*)\|([^|]*)\|", line)
        if match:
            tools[match.group(1)] = line
    return tools


def tool_sections(text: str) -> set[str]:
    return set(re.findall(r"^###\s+4\.\d+\s+(wp_[a-z0-9_]+)", text, flags=re.MULTILINE))


def check_tools(endpoints: dict[tuple[str, str], str]) -> None:
    path = ROOT / "docs" / "ai-tools.md"
    if not path.exists() or not endpoints:
        return
    text = read(path)
    tools = registry_tools(text)
    sections = tool_sections(text)
    for tool in sorted(set(tools) - sections):
        err(f"AI 工具 {tool} 已在注册表登记但缺少定义章节")
    for tool in sorted(sections - set(tools)):
        err(f"AI 工具 {tool} 有定义章节但未在注册表登记")
    route_set = {route for _, route in endpoints}
    for tool, line in sorted(tools.items()):
        cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
        if len(cells) < 9:
            err(f"AI 工具 {tool} 注册表行字段不足（应为 9 列）")
            continue
        endpoint_cell = cells[7]
        # 本地（不调用 WordPress 端点）的工具允许用「本地」标注。
        if endpoint_cell in ("本地", "—", "-"):
            continue
        match = re.match(r"(GET|POST|PATCH|PUT|DELETE)\s+(/\S+)", endpoint_cell)
        if not match:
            err(f"AI 工具 {tool} 的端点列无法解析: {endpoint_cell}")
            continue
        method, route = match.group(1), match.group(2)
        if (method, route) not in endpoints:
            err(f"AI 工具 {tool} 引用了不存在的端点 {method} {route}")


def check_sql() -> None:
    path = ROOT / "docs" / "sql" / "0001_init.sql"
    if not path.exists():
        err("docs/sql/0001_init.sql 缺失")
        return
    script = read(path)
    connection = sqlite3.connect(":memory:")
    try:
        connection.executescript(script)
        tables = {
            row[0]
            for row in connection.execute(
                "SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"
            )
        }
        connection.execute("PRAGMA foreign_key_check")
    except sqlite3.Error as exc:
        err(f"初始 DDL 无法在 SQLite 中执行: {exc}")
        return
    finally:
        connection.close()

    declared = set(re.findall(r"CREATE TABLE(?:\s+IF NOT EXISTS)?\s+\"?(\w+)\"?", script, flags=re.IGNORECASE))
    if tables != declared:
        err(f"DDL 实际创建的表与声明不一致: 实际 {sorted(tables)}，声明 {sorted(declared)}")

    # 后续迁移（0002、0003…）建的表不在初始 DDL 镜像里，权威来源是 relay/migrations。
    migration_tables = set(declared)
    for migration in sorted((ROOT / "relay" / "migrations").glob("*.sql")):
        migration_tables |= set(
            re.findall(
                r"CREATE TABLE(?:\s+IF NOT EXISTS)?\s+\"?(\w+)\"?",
                read(migration),
                flags=re.IGNORECASE,
            )
        )

    schema_doc = ROOT / "docs" / "database-schema.md"
    if schema_doc.exists():
        documented = set(re.findall(r"^-\s+`?([a-z_]+)`?：", read(schema_doc), flags=re.MULTILINE))
        missing = documented - migration_tables
        if missing:
            err(f"数据库设计中的表未在任何迁移中创建: {sorted(missing)}")


def check_ddl_sync() -> None:
    """docs/sql 的 DDL 是文档镜像，relay/migrations 才是权威版本，两者不得漂移。"""
    doc = ROOT / "docs" / "sql" / "0001_init.sql"
    migration = ROOT / "relay" / "migrations" / "0001_init.sql"
    if not doc.exists() or not migration.exists():
        return

    transaction_re = re.compile(r"^(BEGIN|ROLLBACK)\b|^(COMMIT|END)\b", re.IGNORECASE)

    def statements(path: Path) -> list[str]:
        result = []
        for raw in read(path).splitlines():
            line = raw.split("--", 1)[0]
            line = re.sub(r"\s+", " ", line).strip()
            if not line:
                continue
            # 文档镜像自带事务包裹；迁移文件由迁移器在自身事务内执行，故忽略事务控制语句。
            if transaction_re.match(line):
                continue
            result.append(line)
        return result

    if statements(doc) != statements(migration):
        err(
            "docs/sql/0001_init.sql 与 relay/migrations/0001_init.sql 的 SQL 语句不一致"
            "（文档与迁移漂移；请同步两个文件）"
        )


def check_index_coverage(files: list[Path]) -> None:
    referenced: set[Path] = set()
    for path in files:
        for target in LINK_RE.findall(read(path)):
            raw = target.strip()
            if raw.startswith(("http://", "https://", "mailto:", "#")):
                continue
            raw = raw.split("#", 1)[0]
            if not raw or "{{" in raw or " " in raw:
                continue
            resolved = (path.parent / raw).resolve()
            if resolved.suffix == ".md" and resolved.exists():
                referenced.add(resolved)
    for path in files:
        if path == ROOT / "README.md":
            continue
        if path not in referenced:
            warn(f"{rel(path)}: 没有被任何文档链接引用（请在 docs/README.md 登记）")


def check_config_consistency(catalog: set[str]) -> None:
    keys = config_keys()
    if not keys:
        return
    for name in ("docs/deployment.md", "docs/development.md"):
        path = ROOT / name
        if not path.exists():
            continue
        for token in sorted(set(CONFIG_RE.findall(strip_fenced_blocks(read(path))))):
            if token in keys or token in catalog:
                continue
            err(f"{name}: 配置项 {token} 未在 docs/config-reference.md 登记")


def main() -> int:
    parser = argparse.ArgumentParser(description="检查 WP Bot Assistant 文档一致性")
    parser.add_argument("-v", "--verbose", action="store_true", help="输出检查项细节")
    args = parser.parse_args()

    files = markdown_files()
    if args.verbose:
        print(f"扫描 Markdown 文件 {len(files)} 篇")

    catalog = catalog_error_codes()
    endpoints = api_reference_endpoints()

    check_headers(files)
    check_text_hygiene(files)
    check_adr()
    check_links(files)
    check_error_codes(files, catalog)
    check_endpoints()
    check_tools(endpoints)
    check_sql()
    check_ddl_sync()
    check_index_coverage(files)
    check_config_consistency(catalog)

    print(f"文档 {len(files)} 篇｜错误码 {len(catalog)} 个｜端点 {len(endpoints)} 个")
    for message in WARNINGS:
        print(f"[WARN] {message}")
    for message in ERRORS:
        print(f"[ERROR] {message}")
    if ERRORS:
        print(f"\n检查失败：{len(ERRORS)} 个错误，{len(WARNINGS)} 个警告")
        return 1
    print(f"\n检查通过：0 个错误，{len(WARNINGS)} 个警告")
    return 0


if __name__ == "__main__":
    sys.exit(main())
