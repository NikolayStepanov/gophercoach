# Материалы раздела «Обучение» (gophercoach)

Шесть учебных задач в базовом формате платформы (`mode: functions`: студент
реализует функцию с заданной сигнатурой, проверка — Go-тестами). Задачи
придуманы и оформлены агентом для тренировки базовых приёмов Go.

| # | id | Тема | Функция |
|---|----|------|---------|
| 1 | `reverse_slice` | слайсы | `Reverse(nums []int) []int` — новый слайс в обратном порядке, вход не изменять |
| 2 | `max_subarray_sum` | слайсы / алгоритмы | `MaxSubarraySum(nums []int) int` — алгоритм Кадане |
| 3 | `palindrome` | строки | `IsPalindrome(s string) bool` — без учёта регистра (юникод) |
| 4 | `reverse_words` | строки | `ReverseWords(s string) string` — слова в обратном порядке |
| 5 | `word_frequency` | map | `WordFrequency(s string) map[string]int` — частота слов в нижнем регистре |
| 6 | `first_unique_char` | map | `FirstUniqueChar(s string) (rune, bool)` — первый уникальный символ |

## Структура папки задачи

```
<task_id>/
  meta.yaml        id, section: training, mode: functions, сигнатура, ограничения
  task.md          условие с примерами
  template.go      заглушка для редактора студента (компилируется)
  solution_test.go автотесты
  reference.go     эталонное решение — ТОЛЬКО здесь и на сервере (TASKS_DIR), в git не коммитить
```

## Требования к задаче

- эталон `reference.go` проходит все тесты: `go test` с `solution.go = reference.go`;
- заглушка `template.go` падает на тех же тестах;
- только стандартная библиотека Go, пакет `main`.

Демо-копии без `reference.go` лежат в `testdata/tasks/<task_id>/` — они видны
на локальном стенде и в CI. Проверка «эталон проходит, заглушка падает»
выполняется при подготовке задач и защищена тестами платформы.

## Деплой

Папки `materials/training/*` копируются в каталог заданий сервера (`TASKS_DIR`)
целиком, включая `reference.go`, затем `docker compose restart server`.
Папка в git не отслеживается; `.gitignore` страхует `reference.go` от
случайного коммита.
