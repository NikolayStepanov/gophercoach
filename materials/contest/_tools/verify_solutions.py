"""Проверка решений задач конкурса Route 256 против тестов из внешнего хранилища.

Тесты НЕ хранятся в репозитории проекта. Они лежат внешне:
    C:/Teaching/AI/files/Contest/<N>/<tests|tests2>/N   — вход
    C:/Teaching/AI/files/Contest/<N>/<tests|tests2>/N.a — ожидаемый вывод

Типы проверки (см. TASKS):
    exact    — побайтовое сравнение вывода (CRLF->LF, хвостовые переводы строк не значимы)
    multiset — сравнение мультимножества строк (задача 8: порядок строк вывода произвольный)
    robots   — валидатор задачи 4: два простых непересекающихся маршрута, назначение роботов
               по углам произвольное (условие: "какой из роботов окажется в верхней левой
               клетке, а какой в правой нижней — не важно")
    marks    — валидатор задачи 6: ответ неуникален ("выведите любой"), поэтому проверяем,
               что удаление выбранной строки i и столбца j даёт минимум, равный оптимуму

Использование:
    python verify_solutions.py                       # все задачи: материалы + варианты + референс
    python verify_solutions.py 4 путь/к/решению.go   # одно решение для одной задачи
"""

import subprocess
import sys
import tempfile
from collections import deque
from pathlib import Path

GO = r"C:\Program Files\Go\bin\go.exe"
SRC = Path(r"C:\Teaching\AI\files\Contest")
ROOT = Path(__file__).resolve().parent.parent  # materials/contest

# номер задачи -> (подкаталог с тестами, тип проверки)
TASKS = {
    1: ("tests", "exact"),
    2: ("tests", "exact"),
    3: ("tests", "exact"),
    4: ("tests", "robots"),
    5: ("tests", "exact"),   # tests = 11 тестов (полный набор); test3 (тесты 10,11) — подмножество
    6: ("tests2", "marks"),
    7: ("tests", "exact"),
    8: ("tests", "multiset"),
    9: ("tests", "exact"),
    10: (None, None),        # локальных тестов нет (авторские тесты не опубликованы)
}

NEIGHBORS = ((1, 0), (-1, 0), (0, 1), (0, -1))


def normalize(data: bytes, sort_lines: bool = False) -> str:
    text = data.decode("utf-8", "replace").replace("\r\n", "\n").replace("\r", "\n")
    lines = text.split("\n")
    while lines and lines[-1] == "":
        lines.pop()
    if sort_lines:
        lines = sorted(lines)
    return "\n".join(lines) + "\n"


# ---------------------------------------------------------------- checkers


def check_exact(got: str, want: str) -> str | None:
    return None if got == want else "вывод не совпал с эталоном"


def check_robots(inp: str, out: str) -> str | None:
    """Задача 4. Валидация схемы склада с маршрутами без эталонного ответа."""
    tokens = inp.split()
    t = int(tokens[0])
    pos = 1
    out_lines = [ln.rstrip() for ln in normalize(out.encode()).split("\n")]
    if out_lines and out_lines[-1] == "":
        out_lines.pop()
    oi = 0

    for case in range(1, t + 1):
        n, m = int(tokens[pos]), int(tokens[pos + 1])
        pos += 2
        grid = tokens[pos : pos + n]
        pos += n

        if oi + n > len(out_lines):
            return f"тест {case}: вывод оборвался (нужно {n} строк)"
        ogrid = [ln[:m] for ln in out_lines[oi : oi + n]]
        oi += n
        if any(len(ln) < m for ln in ogrid):
            return f"тест {case}: строка вывода короче {m}"

        a_pos = b_pos = None
        for r in range(n):
            for c in range(m):
                ch = ogrid[r][c]
                if ch not in ".#ABab":
                    return f"тест {case}: недопустимый символ {ch!r} в ({r+1},{c+1})"
                if grid[r][c] == "#" and ch != "#":
                    return f"тест {case}: стойка в ({r+1},{c+1}) изменена"
                if ch == "A":
                    if a_pos is not None or grid[r][c] != "A":
                        return f"тест {case}: робот A не на своём месте"
                    a_pos = (r, c)
                if ch == "B":
                    if b_pos is not None or grid[r][c] != "B":
                        return f"тест {case}: робот B не на своём месте"
                    b_pos = (r, c)
        if a_pos is None or b_pos is None:
            return f"тест {case}: робот пропал из вывода"

        path_a = {a_pos} | {(r, c) for r in range(n) for c in range(m) if ogrid[r][c] == "a"}
        path_b = {b_pos} | {(r, c) for r in range(n) for c in range(m) if ogrid[r][c] == "b"}
        for (r, c) in path_a:
            if grid[r][c] == "#":
                return f"тест {case}: маршрут A проходит через стойку"
        for (r, c) in path_b:
            if grid[r][c] == "#":
                return f"тест {case}: маршрут B проходит через стойку"

        def simple_path(path: set, start: tuple, corner: tuple) -> str | None:
            if start == corner:
                return None if len(path) == 1 else "робот на целевом углу, но есть лишние клетки"
            if corner not in path:
                return "угол не входит в маршрут"
            seen = {start}
            dq = deque([start])
            while dq:
                r, c = dq.popleft()
                for dr, dc in NEIGHBORS:
                    q = (r + dr, c + dc)
                    if q in path and q not in seen:
                        seen.add(q)
                        dq.append(q)
            if len(seen) != len(path):
                return "маршрут несвязный"
            ends = []
            for (r, c) in path:
                deg = sum((r + dr, c + dc) in path for dr, dc in NEIGHBORS)
                if deg == 1:
                    ends.append((r, c))
                elif deg != 2:
                    return "маршрут не простой (есть развилка или тупик)"
            if len(ends) != 2 or set(ends) != {start, corner}:
                return "концы маршрута — не робот и угол"
            return None

        # назначение роботов по углам произвольное — пробуем оба варианта
        err1a = simple_path(path_a, a_pos, (0, 0))
        err1b = simple_path(path_b, b_pos, (n - 1, m - 1))
        err2a = simple_path(path_a, a_pos, (n - 1, m - 1))
        err2b = simple_path(path_b, b_pos, (0, 0))
        if (err1a or err1b) and (err2a or err2b):
            return f"тест {case}: маршруты невалидны ({'; '.join(e for e in (err1a, err1b) if e)})"

    if oi != len(out_lines):
        return "лишние строки в выводе"
    return None


def check_marks(inp: str, out: str) -> str | None:
    """Задача 6. Ответ неуникален: минимум после удаления строки i и столбца j
    должен быть равен оптимальному (максимально достижимому)."""
    tokens = inp.split()
    t = int(tokens[0])
    pos = 1
    res = out.split()
    oi = 0

    for case in range(1, t + 1):
        n, m = int(tokens[pos]), int(tokens[pos + 1])
        pos += 2
        rows = []
        for _ in range(n):
            row = tokens[pos]
            pos += 1
            while len(row) < m:  # на случай, если цифры разделены пробелами
                row += tokens[pos]
                pos += 1
            rows.append(row[:m])

        if oi + 2 > len(res):
            return f"тест {case}: вывод оборвался (нужны два числа)"
        i, j = int(res[oi]) - 1, int(res[oi + 1]) - 1
        oi += 2
        if not (0 <= i < n and 0 <= j < m):
            return f"тест {case}: ответ ({i+1},{j+1}) вне таблицы {n}x{m}"

        value = min(rows[r][c] for r in range(n) if r != i for c in range(m) if c != j)

        def feasible(threshold: str) -> bool:
            """Можно ли одной строкой и одним столбцом покрыть все клетки < threshold."""
            bad = [(r, c) for r in range(n) for c in range(m) if rows[r][c] < threshold]
            if not bad:
                return True
            r1, c1 = bad[0]
            col = None  # случай: удаляем строку r1, остаток — в один столбец
            for (r, c) in bad:
                if r == r1:
                    continue
                if col is None:
                    col = c
                elif col != c:
                    break
            else:
                return True
            row = None  # случай: удаляем столбец c1, остаток — в одну строку
            for (r, c) in bad:
                if c == c1:
                    continue
                if row is None:
                    row = r
                elif row != r:
                    return False
            return True

        optimal = max(v for v in "12345" if feasible(v))
        if value != optimal:
            return f"тест {case}: минимум после удаления = {value}, оптимум = {optimal}"
    return None


CHECKERS = {
    "exact": lambda inp, got, want: check_exact(got, want),
    "multiset": lambda inp, got, want: check_exact(
        "\n".join(sorted(got.splitlines())) + "\n",
        "\n".join(sorted(want.splitlines())) + "\n",
    ),
    "robots": lambda inp, got, want: check_robots(inp, got),
    "marks": lambda inp, got, want: check_marks(inp, got),
}


# ---------------------------------------------------------------- runner


def solutions_for(num: int) -> list[tuple[str, Path]]:
    """Решения для проверки: материалы -> варианты -> референс."""
    items: list[tuple[str, Path]] = []
    ms = ROOT / f"task_{num:02d}"
    sol = ms / "solution.go"
    if sol.exists():
        items.append(("materials", sol))
    variants = sorted((ms / "variants").glob("*.go")) if (ms / "variants").is_dir() else []
    for v in variants:
        items.append((f"variant:{v.name}", v))
    ref = ROOT / "_reference" / "ivangurin" / (f"task{num}" if num <= 7 else f"training_task{num}") / "main.go"
    if ref.exists():
        items.append(("reference", ref))
    return items


def run_solution(num: int, label: str, path: Path, tmp: Path) -> tuple[bool, str]:
    subdir, checker_name = TASKS[num]
    exe = tmp / f"t{num}_{abs(hash(str(path))) & 0xFFFF}.exe"
    build = subprocess.run(
        [GO, "build", "-o", str(exe), str(path)],
        capture_output=True, text=True, timeout=180,
    )
    if build.returncode != 0:
        return False, "BUILD FAILED: " + build.stderr.strip().splitlines()[0][:200]

    if subdir is None:
        return True, "тестов нет, сборка OK"

    tests_dir = SRC / str(num) / subdir
    inputs = sorted((p for p in tests_dir.iterdir() if p.name.isdigit()), key=lambda p: int(p.name))
    failed = []
    for inp in inputs:
        ans = tests_dir / f"{inp.name}.a"
        try:
            run = subprocess.run(
                [str(exe)], stdin=inp.open("rb"), capture_output=True, timeout=15
            )
        except subprocess.TimeoutExpired:
            failed.append(f"{inp.name}: TIMEOUT")
            continue
        if run.returncode != 0:
            failed.append(f"{inp.name}: exit code {run.returncode}")
            continue
        got = normalize(run.stdout)
        want = normalize(ans.read_bytes())
        err = CHECKERS[checker_name](inp.read_text(encoding="utf-8", errors="replace"), got, want)
        if err:
            failed.append(f"{inp.name}: {err}")
    if failed:
        return False, f"{len(failed)}/{len(inputs)} не пройдено: " + "; ".join(failed[:3])
    return True, f"{len(inputs)}/{len(inputs)} OK"


def main() -> int:
    tmp = Path(tempfile.mkdtemp(prefix="contest_verify_"))
    if len(sys.argv) == 3:
        jobs = [(int(sys.argv[1]), ("cli", Path(sys.argv[2])))]
    else:
        jobs = [(num, item) for num in sorted(TASKS) for item in solutions_for(num)]

    ok_all = True
    for num, (label, path) in jobs:
        ok, msg = run_solution(num, label, path, tmp)
        ok_all = ok_all and ok
        print(f"task {num:2d} [{label:>22}]: {'OK  ' if ok else 'FAIL'} {msg}")
    return 0 if ok_all else 1


if __name__ == "__main__":
    sys.exit(main())
