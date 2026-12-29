# Локальные аудиофайлы

Аудиофайлы в этом каталоге исключены из Git. Для запуска ASR можно использовать собственную разрешённую запись.

Для smoke test этапа 1 локально скачан `ruslan-01.wav` (3,92 с, моно, SHA-256 `e72cbeeda33614f85309f8f99f39489279fda02929ae64cfef2f23aa861de544`). Это [образец 01 корпуса RUSLAN](https://github.com/ruslan-corpus/ruslan-corpus.github.io/blob/master/index.html), авторы корпуса Lenar Gabdrakhmanov, Rustem Garaev и Evgenii Razinkov; на странице корпуса указана лицензия [CC BY-NC-SA 4.0](https://creativecommons.org/licenses/by-nc-sa/4.0/). Ожидаемая фраза: «Это было в октябре тысяча девятьсот сорок пятого года». Для воспроизведения можно скачать [исходный WAV](https://github.com/ruslan-corpus/ruslan-corpus.github.io/blob/master/audio/01.wav) и сохранить его как `audio/ruslan-01.wav`. Файл нужен только для smoke test и не входит в экспериментальные наборы.

Для будущих экспериментов сохраняйте источник и условия использования каждого файла. Не применяйте конфиденциальные разговоры клиентов.

## Набор этапа 5

Локально скачаны открытые образцы `01.wav`–`09.wav` [корпуса RUSLAN](https://github.com/ruslan-corpus/ruslan-corpus.github.io/blob/master/index.html) как `audio/ruslan-01.wav`–`audio/ruslan-09.wav`. Авторы корпуса: Lenar Gabdrakhmanov, Rustem Garaev, Evgenii Razinkov. На странице корпуса указана лицензия [CC BY-NC-SA 4.0](https://creativecommons.org/licenses/by-nc-sa/4.0/); использовать производные файлы следует с сохранением атрибуции, некоммерческим характером и теми же условиями распространения. Адрес исходного файла: `https://raw.githubusercontent.com/ruslan-corpus/ruslan-corpus.github.io/master/audio/NN.wav`, где `NN` от `01` до `09`.

Команда `python scripts/make_dataset.py` локально пересэмплирует эти девять моно WAV до 16 кГц и соединяет **целые** короткие записи последовательно. Она создаёт восемь файлов по 11–13 с, один по 41 с и один по 88 с в `audio/dataset/`. Объединение выполняется только при подготовке входных данных; диспетчер затем назначает каждый итоговый файл целиком одному Worker. Составные записи повторяют исходные фразы, поэтому набор годится для проверки распределения и времени работы, но не отражает разнообразие реальных звонков.

Исходные и производные WAV исключены из Git; SHA-256 производных файлов записаны в `experiments/dataset_checksums.csv`. Для воспроизведения нужны все девять исходных файлов, Python 3.12 и этот скрипт. `audioop` входит в Python 3.12; совместимость скрипта с Python 3.13 не проверялась.
