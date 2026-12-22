"""Извлечение условий задач из сохранённых страниц Techpoint (.mhtml) в Markdown.

Использование: python extract_statements.py
Читает  .mhtml из исходной папки конкурса, пишет .md в указанные выходные папки.
Конфигурация зашита ниже (SRC, OUT) — разовая конвертация, не универсальный инструмент.
"""

import email
import re
from pathlib import Path

from bs4 import BeautifulSoup, NavigableString, Tag

SRC = Path(r"C:\Teaching\AI\files\Contest")
OUT = Path(r"C:\Teaching\AI\gophercoach\materials\contest")

# mhtml-файл -> куда положить извлечённое условие.
# Номера папок исходной папки не совпадают с содержимым страниц, поэтому привязка вручную.
TARGETS = {
    r"2\2.mhtml": OUT / "task_02" / "task.md",
    r"8\8.3-Покер.mhtml": OUT / "task_08" / "task.md",
    r"9\Techpoint.mhtml": OUT / "task_09" / "task.md",
    r"3\3.Автомобильные номера.mhtml": OUT / "_extra_statements" / "03_Автомобильные_номера.md",
    r"4\4 Битва за кондиционер.mhtml": OUT / "_extra_statements" / "04_Битва_за_кондиционер.md",
    r"5\5 Компрессия данных.mhtml": OUT / "_extra_statements" / "05_Компрессия_данных.md",
    r"6\6.Терминал.mhtml": OUT / "_extra_statements" / "06_Терминал.md",
    r"8\Techpoint.mhtml": OUT / "_extra_statements" / "08_k-пила.md",
}


def load_html(path: Path) -> tuple[str, str]:
    """Возвращает (html, snapshot_url) из .mhtml."""
    msg = email.message_from_bytes(path.read_bytes())
    url = msg.get("Snapshot-Content-Location", "")
    for part in msg.walk():
        if part.get_content_type() == "text/html":
            return part.get_payload(decode=True).decode("utf-8", "replace"), url
    raise ValueError(f"no html part in {path}")


def replace_katex(soup: BeautifulSoup) -> None:
    """Заменяет каждый span.katex на $latex$ из annotation."""
    for katex in soup.select("span.katex"):
        ann = katex.find("annotation")
        if not ann:
            continue
        latex = ann.get_text().strip()
        display = katex.parent is not None and "katex-display" in (katex.parent.get("class") or [])
        katex.replace_with(f"$${latex}$$" if display else f"${latex}$")


def inline_md(el: Tag) -> str:
    """Текст элемента с сохранением <br>, <b>, <code>."""
    for br in el.find_all("br"):
        br.replace_with("\n")
    parts: list[str] = []

    def rec(node) -> None:
        if isinstance(node, NavigableString):
            parts.append(str(node))
            return
        name = node.name
        if name in ("b", "strong"):
            parts.append("**" + node.get_text() + "**")
        elif name in ("i", "em"):
            parts.append("*" + node.get_text() + "*")
        elif name == "code":
            parts.append("`" + node.get_text() + "`")
        else:
            for ch in node.children:
                rec(ch)

    rec(el)
    return re.sub(r"[ \t]+\n", "\n", "".join(parts)).strip()


def block_md(box: Tag) -> list[str]:
    """Разбивает блок условия на markdown-абзацы по блочным потомкам."""
    out: list[str] = []
    for el in box.find_all(recursive=False):
        if not isinstance(el, Tag):
            continue
        name = el.name
        if name in ("h2", "h3"):
            text = el.get_text(" ", strip=True)
            if text != "Условие задачи":  # заголовок секции дублирует заголовок файла
                out.append("## " + text)
        elif name == "pre":
            out.append("```text\n" + el.get_text().rstrip("\n") + "\n```")
        elif name in ("ul", "ol"):
            for li in el.find_all("li", recursive=False):
                out.append("- " + inline_md(li))
        else:  # div/p с текстом условия
            text = inline_md(el)
            if text:
                out.append(text)
    return out


def extract(path: Path) -> str:
    html, url = load_html(path)
    soup = BeautifulSoup(html, "html.parser")
    replace_katex(soup)

    heading = soup.find("h1")
    title = heading.get_text(" ", strip=True) if heading else path.stem
    title = re.sub(r"^\d+\s*", "", title)  # убрать ведущий номер задачи

    page_text = soup.get_text(" ", strip=True)
    time_limit = re.search(r"([\d.,]+)\s*Мс", page_text)
    mem_limit = re.search(r"(\d+)\s*Мб", page_text)

    boxes = [
        sec
        for sec in soup.find_all("section")
        if any(str(x).startswith("_conditionBox") for x in (sec.get("class") or []))
    ]
    parts = [f"# {title}", ""]
    if url:
        parts += [f"Источник: {url}", ""]
    for box in boxes:
        parts += block_md(box) + [""]

    md = "\n".join(parts).rstrip() + "\n"
    # нормализация: концы строк, маркеры списков из KaTeX, пустые строки
    md = md.replace("\r\n", "\n").replace("\r", "\n")
    md = re.sub(r"^\$\$\\bullet\$\$\s*", "- ", md, flags=re.M)
    md = md.replace("$$\\bullet$$", "•")
    md = re.sub(r"\n{3,}", "\n\n", md)
    limits = []
    if time_limit:
        limits.append(f"time_limit_ms: {time_limit.group(1).replace(',', '')}")
    if mem_limit:
        limits.append(f"memory_limit_mb: {mem_limit.group(1)}")
    return md, url, title, limits


def main() -> None:
    for rel, dest in TARGETS.items():
        src = SRC / rel
        if not src.exists():
            print(f"SKIP (not found): {src}")
            continue
        md, url, title, limits = extract(src)
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(md, encoding="utf-8", newline="\n")
        print(f"OK  {rel} -> {dest}")
        print(f"    title: {title}")
        print(f"    url:   {url}")
        print(f"    limits: {'; '.join(limits) or 'не найдены'}")


if __name__ == "__main__":
    main()
