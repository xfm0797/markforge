#!/usr/bin/env python3
"""MarkForge 进程外插件示例（Python）。

协议：stdin/stdout 上的 JSON Lines。
请求: {"id": 1, "hook": "transformHTML", "payload": {...}}
响应: {"id": 1, "ok": true, "payload": {...}} 或 {"id": 1, "ok": false, "error": "..."}

支持钩子：init / beforeBuild / transformHTML / afterBuild / shortcode / shutdown
"""
import json
import sys


def handle(hook: str, payload: dict) -> dict:
    if hook == "shortcode":  # {{< hello name="世界" >}}
        params = payload.get("params", {}) or {}
        name = params.get("name") or params.get("0") or "朋友"
        greeting = payload.get("options", {}).get("greeting", "你好")
        return {"html": f"<span class=\"mf-badge\">{greeting}，{name}！来自 Python 插件</span>"}

    if hook == "beforeBuild":
        return {}  # 只读场景，无需返回

    if hook == "transformHTML":
        # 示例：这里保持正文不变；可按需做文本替换、注入组件等
        return {"html": payload.get("html", "")}

    if hook == "afterBuild":
        # 写一个文件到输出目录，演示插件如何扩展构建产物
        return {"files": {"plugin-echo.txt": "本文件由示例插件 hello-python 生成。\n"}}

    return {}


def main() -> None:
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        req = json.loads(line)
        try:
            out = handle(req.get("hook", ""), req.get("payload") or {})
            resp = {"id": req.get("id"), "ok": True, "payload": out}
        except Exception as exc:  # noqa: BLE001
            resp = {"id": req.get("id"), "ok": False, "error": str(exc)}
        sys.stdout.write(json.dumps(resp, ensure_ascii=False) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
