# НИР: распределение заданий на распознавание речи

Локальный исследовательский прототип для сравнения Round Robin, Least Queue и Least Workload при распределении **целых аудиозаписей** между 1–3 параллельными обработчиками. Выполнены этапы 0–7: CLI, пакетное распределение, параллельное исполнение, метрики, эксперименты, анализ данных и материалы отчёта. Серии mock и ASR хранятся отдельно.

## Документы

- [План реализации](docs/plan.md) — этапы, критерии готовности и методика сравнения.
- [Архитектура](docs/architecture.md) — компоненты, контракты и связь с предыдущей НИР.
- [Прогресс](docs/progress.md) — фактическое состояние и проверенное окружение.
- [Методика](docs/methodology.md) — входные партии, матрица и правила измерения.
- [Анализ](docs/analysis.md) — сводные результаты, ограничения и прослеживаемость до сырых данных.
- [Черновик отчёта](docs/draft_report.md) и [схемы](docs/diagrams.md) — материалы для последующего Word/PDF.
- [Комплект отчёта](report/README.md) — состав, данные для проверки и приватный журнал команд.
- [AGENTS.md](AGENTS.md) — полные требования проекта.

Предыдущий отчёт предоставлен как `Отчет_по_НИР_Поздеев.pdf` **в корне проекта**. Это частный исходный материал; файл не переносился и не публиковался. В нём описана проектируемая система речевой аналитики, но его наличие не подтверждает, что эта система была реализована.

## Распознавание одного файла (этап 1)

На Windows с Python 3.12 из корня проекта:

```powershell
python -m venv .venv
.\.venv\Scripts\python.exe -m pip install -r asr\requirements.txt
.\.venv\Scripts\python.exe asr\single_file.py audio\your-recording.wav --model tiny --language ru --cpu-threads 1 --compute-type int8 --beam-size 1
```

Замените `audio\your-recording.wav` на путь к своему разрешённому файлу. Первый запуск с именем модели `tiny` скачивает её в `.models`; в проверенной среде файл `model.bin` занял 75 538 270 байт. Если модель уже скачана, добавьте `--offline`. Локальную модель можно передать как путь через `--model`. Для другой среды совместимость Python и зависимостей нужно проверить отдельно.

Скрипт загружает модель на CPU, распознаёт **весь** файл и сохраняет `transcript.txt` и `transcript.json` в уникальной папке под `results/asr-single`. В JSON отдельно записаны время загрузки модели и время распознавания, включающее чтение всех сегментов. Папки `.venv`, `.models`, `audio` и `results` не предназначены для Git. Проверенный образец и его лицензия описаны в [audio/README.md](audio/README.md).

## Пакетное распределение (этап 2)

`internal/scheduler.Plan` принимает записи в исходном порядке, начальные состояния Worker и один из алгоритмов `rr`, `least-queue`, `least-workload`. Он возвращает задания в порядке входа и отдельную очередь для каждого Worker. Назначения завершаются **до** обработки; на этапе 2 обработчики ещё не запускаются. Правила выбора и контрольный пример описаны в [плане](docs/plan.md).

Проверка из корня проекта, если `go` доступен в `PATH`:

```powershell
go test ./...
go vet ./...
```

В проверенной среде Go установлен как `C:\Program Files\Go\bin\go.exe`, но не добавлен в `PATH`, поэтому команды запускались по полному пути.

## Параллельное исполнение (этап 3)

`internal/worker.RunBatch` запускает по одной Go goroutine на непустую очередь. В mock-режиме задержка определяется длительностью записи и заданным масштабом; внешний процесс не нужен. В ASR-режиме каждый Worker запускает **свой** `asr/worker.py`, ждёт сообщения `READY`, затем передаёт задания по JSON Lines. Модель загружается один раз на процесс. Для каждого JobID создаётся отдельная папка с `result.json` и, при успехе, `transcript.txt`. Ошибка одного файла не останавливает остальные задания. Уже существующая папка JobID не перезаписывается.

Пока нет CLI, воспроизводимые проверки запускаются как Go-тесты. Для сохранения mock-результатов трёх Worker в новой папке:

```powershell
$env:NIR_MOCK_OUTPUT = (Join-Path (Get-Location).Path 'results/stage3-mock-demo')
go test ./internal/worker -run TestMockWorkersOverlapAndEachQueueIsSequential -count=1 -v
```

Для реального ASR нужны `.venv`, `audio/ruslan-01.wav` и заранее загруженная в `.models` модель `tiny` из этапа 1. Пример проверки двух Python-процессов:

```powershell
$env:NIR_ASR_SMOKE = '1'
$env:NIR_ASR_WORKERS = '2'
$env:NIR_ASR_OUTPUT = (Join-Path (Get-Location).Path 'results/stage3-asr-demo')
go test ./internal/worker -run TestRealASRSmoke -count=1 -v
```

Можно указать `NIR_ASR_WORKERS = '1'`. В тесте намеренно есть один отсутствующий файл: он сохраняется как `FAILED`, а остальные должны завершиться. Для каждого повтора выбирайте новую папку вывода. Если Go не в `PATH`, используйте `& 'C:\Program Files\Go\bin\go.exe'` вместо `go`. Проверенные артефакты лежат в `results/stage3-mock-3workers`, `results/stage3-real-smoke` и `results/stage3-real-smoke-2workers`; это только smoke tests, не экспериментальное сравнение алгоритмов.

## Предполагаемая структура

Каталоги создаются тогда, когда в них появляется содержимое: `cmd/nir` (CLI), `internal/model`, `internal/scheduler`, `internal/worker`, `internal/transcriber`, `internal/pipeline`, `internal/metrics` (Go), `asr` (Python), `scripts` (запуск и графики), `audio` (разрешённые локальные записи), `experiments` (упорядоченные manifest-файлы), `results` и `graphs` (артефакты), `docs` (методика и материалы отчёта). Go-модуль имеет локальное имя `nir`; при публикации кода понадобится отдельно выбрать импортный путь.

## CLI и эксперименты (этапы 4–5)

Нужны Go, Python 3.12 и девять разрешённых исходных WAV, перечисленных в [audio/README.md](audio/README.md). На Windows, находясь в корне проекта:

```powershell
python scripts/make_dataset.py
go run ./cmd/nir -mode mock -workers 3 -algorithm least-workload -manifest experiments/heterogeneous.csv -output results/manual -scenario C -repeat 1
go run ./cmd/nir -mode asr -workers 3 -algorithm rr -manifest experiments/heterogeneous.csv -output results/manual -model tiny -cpu-threads 1 -python .venv/Scripts/python.exe -offline
```

Если `go` отсутствует в `PATH`, используйте `& 'C:\Program Files\Go\bin\go.exe' run ./cmd/nir ...`. Пример ASR с `-offline` требует ранее скачанной модели `tiny` в `.models` и установленного `asr/requirements.txt` в `.venv`. При первом получении модели снимите `-offline`; это скачивание не входит в измерение партии. Для WAV длительность определяется локально, для других форматов нужен `ffprobe`, его путь можно передать флагом `-ffprobe`. В manifest длительность сверяется с файлом.

Полная матрица трёх сценариев и трёх повторов:

```powershell
.\scripts\run_experiments.ps1 -Mode mock -Repeats 3 -Workers 3
.\scripts\run_experiments.ps1 -Mode asr -Repeats 3 -Workers 3
```

Скрипт собирает CLI и сохраняет каждый запуск в уникальном подкаталоге `results/experiments/<mode>`. Один запуск создаёт `metrics.csv`, `metrics.json`, `meta.json`, `errors.json` и отдельные транскрипты по JobID. Параметры, порядок файлов и условия измерения указаны в [методике](docs/methodology.md). Сырые данные и аудио исключены из Git; перед переносом проекта сохраните их отдельно. Синтетически составленные записи удобны для проверки алгоритмов, но не заменяют настоящую выборку звонков.

Проверка полноты матрицы:

```powershell
python scripts/check_experiments.py --mode mock --repeats 3 --workers 3
python scripts/check_experiments.py --mode asr --repeats 3 --workers 3
```

Для нового независимого прогона передайте скрипту `-Output results/another-matrix`; иначе результаты допишутся в существующий каталог и проверка обнаружит повторные конфигурации.

## Анализ и графики (этап 6)

Системный Python 3.12 в проверенной среде содержит `matplotlib`. Из корня проекта:

```powershell
python scripts/plot_results.py
```

Команда проверяет обе матрицы, создаёт `results/analysis/run_metrics.csv`, `worker_load.csv`, `summary.csv` и четыре русскоязычных PNG в `graphs/asr/`. Графики mock при необходимости строятся отдельно командой `python scripts/plot_results.py --plot-mode mock`. Числовые наблюдения и ограничения находятся в [анализе](docs/analysis.md).

## Материалы отчёта (этап 7)

[Черновик](docs/draft_report.md) содержит постановку задачи, описание реализации, фактическую таблицу результатов, обсуждение ограничений и заключение. [Диаграммы Mermaid](docs/diagrams.md) охватывают компоненты, последовательность, состояния и блок-схемы трёх алгоритмов. Для повторной проверки и записи фактического текстового лога выполните `python scripts/verify_report.py`; порядок переноса локальных исходных данных описан в [report/README.md](report/README.md). Word/PDF и натуральные скриншоты терминала в комплекте не создавались.

## Расширенная проверка

Из корня проекта запустите:

```powershell
go test ./... -count=3
go vet ./...
python -m unittest discover -s asr -p 'test_*.py' -v
python scripts/verify_report.py
```

Тесты проверяют правила назначения на 120 воспроизводимых партиях, сохранность заданий, ошибки manifest и повреждённого WAV, сбои и таймауты Python-процесса, Unicode в пути и JobID, отмену партии, расчёт метрик и два независимых запуска CLI. Python-тест использует заглушку модели и не загружает веса. Для отдельной проверки настоящего распознавания с локальной моделью `tiny` и разрешённым `audio/ruslan-01.wav`:

```powershell
$env:NIR_ASR_SMOKE = '1'
go test ./internal/transcriber -run '^TestRealASRUnicodeProtocolSmoke$' -count=1 -v
Remove-Item Env:NIR_ASR_SMOKE
```

На проверенном Windows-компьютере Go не добавлен в `PATH`: в командах замените `go` на `& 'C:\Program Files\Go\bin\go.exe'`. История проверок и ограничение `go test -race` записаны в [журнале прогресса](docs/progress.md).
