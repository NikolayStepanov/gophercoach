"""Сборка серверного каталога задач контеста (TASKS_DIR) из materials.

Копирует публичные файлы задач 01-09 (task.md, theory.md, template.go) и генерирует
платформенный meta.yaml (секция contest, режим stdio, режим сравнения вывода).
Тесты (tests/) и эталонные решения (reference.go) НЕ копируются: тесты
преподаватель докладывает на сервер из архива C:/Teaching/AI/files/Contest/<N>/tests,
эталоны — из materials/contest/task_*/solution.go.

Использование:
    python build_tasks.py <целевой_каталог>
"""

import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent  # materials/contest

DEFAULT_TIME_LIMIT_MS = 2000

# номер задачи -> платформенные метаданные
TASKS = {
    1: {"title": "Разность чисел", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Прочитать два числа из stdin и вывести их разность — базовый ввод-вывод.",
        "checker": "exact"},
    2: {"title": "Ошибка округления", "time_limit_ms": 3000,
        "goal": "Обработать данные о денежных операциях с учётом ошибок округления.",
        "checker": "exact"},
    3: {"title": "Система высокой нагрузки", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Проверить корректность последовательности статусов обработки запросов.",
        "checker": "exact"},
    4: {"title": "ASCII-роботы", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Построить два непересекающихся маршрута роботов до противоположных углов склада.",
        "checker": "robots"},
    5: {"title": "Ваня и вирусный файл", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Подсчитать количество скомпрометированных файлов на серверах.",
        "checker": "exact"},
    6: {"title": "Хорошие отметки", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Найти строку и столбец, удаление которых максимизирует минимум в таблице отметок.",
        "checker": "marks"},
    7: {"title": "Похожие логины", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Найти самый длинный префикс, по которому различаются логины.",
        "checker": "exact"},
    8: {"title": "3-Покер", "time_limit_ms": 1000,
        "goal": "Определить победителя в упрощённом варианте покера по пяти картам.",
        "checker": "multiset"},
    9: {"title": "Анализ игрового поля", "time_limit_ms": DEFAULT_TIME_LIMIT_MS,
        "goal": "Найти на игровом поле объект, покрытый максимальным количеством прямоугольников.",
        "checker": "exact"},
}

META_TEMPLATE = """id: {id}
section: contest
mode: stdio
{checker_line}title: "{title}"
short_title: "{title}"
goal: "{goal}"
time_limit_ms: {time_limit_ms}
constraints:
  - "Пакет main, только стандартная библиотека Go."
  - "Максимальный размер файла решения — 64 КБ."
  - "Чтение из stdin, ответ в stdout (формат описан в условии)."
{limits_line}pass_criteria: "Все автоматические тесты пройдены."
"""


def checker_line(checker: str) -> str:
    if checker == "multiset":
        return "compare: multiset\n"
    if checker == "exact":
        return "compare: exact\n"
    return f"validator: {checker}\n"  # robots | marks — ответ неуникален


def limits_line(num: int, time_limit_ms: int) -> str:
    limits = {2: "3 с / 256 МБ", 8: "1 с / 256 МБ"}
    if num not in limits:
        return ""
    return f'  - "Лимиты по условию: {limits[num]} (лимит времени на тест — {time_limit_ms} мс)."\n'


def validate_statement(task_id: str, text: str) -> None:
    """task.md не должен содержать битые fence-ограждения: ``` внутри текстовой
    строки или нечётное число fence-строк — иначе условие отобразится сырым Markdown."""
    fences = 0
    for lineno, line in enumerate(text.splitlines(), start=1):
        if "```" not in line:
            continue
        if not line.lstrip(" \t").startswith("```"):
            raise SystemExit(
                f"{task_id}/task.md:{lineno}: ``` внутри текстовой строки испортит рендеринг условия"
            )
        fences += 1
    if fences % 2:
        raise SystemExit(f"{task_id}/task.md: нечётное число fence-строк ({fences}) — незакрытый блок кода")


def build(target: Path) -> None:
    for num, meta in TASKS.items():
        task_id = f"task_{num:02d}"
        src = ROOT / task_id
        dst = target / task_id
        if not src.is_dir():
            raise SystemExit(f"materials task not found: {src}")
        validate_statement(task_id, (src / "task.md").read_text(encoding="utf-8"))
        dst.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src / "task.md", dst / "task.md")
        theory = src / "theory.md"
        if theory.is_file():
            shutil.copyfile(theory, dst / "theory.md")
        shutil.copyfile(src / "template.go", dst / "template.go")
        (dst / "meta.yaml").write_text(
            META_TEMPLATE.format(
                id=task_id,
                title=meta["title"],
                goal=meta["goal"],
                time_limit_ms=meta["time_limit_ms"],
                checker_line=checker_line(meta["checker"]),
                limits_line=limits_line(num, meta["time_limit_ms"]),
            ),
            encoding="utf-8",
        )
        print(f"{task_id}: {meta['title']} ({meta['checker']}, {meta['time_limit_ms']} мс)")


def main() -> int:
    if len(sys.argv) != 2:
        print(__doc__)
        return 2
    build(Path(sys.argv[1]))
    print("\nГотово. Дополнительно положите в целевой каталог:")
    print("  - tests/ для каждой задачи (из архива Contest/<N>/tests, task_06 — из Contest/6/tests2);")
    print("  - reference.go для каждой задачи (из materials/contest/task_*/solution.go).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
