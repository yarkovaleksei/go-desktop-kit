# Изменения

Формат: разделы по версиям, новые сверху. До `v1.0.0` несовместимое изменение API поднимает minor и описывается здесь.

## Не выпущено

### Добавлено

- `apperr` — ошибка с кодом и параметрами; `MarshalJSON` отдаёт только `code` и `params`.
- `wire` — `Fill` и `Done`: глубокая копия ответа, в которой nil-срезы и nil-словари заменены пустыми.
- `appdirs` — `Resolve`: каталоги настроек, данных, кэша и журнала для Linux, macOS и Windows; переопределения `<PREFIX>_HOME`, `<PREFIX>_CONFIG_DIR`, `<PREFIX>_DATA_DIR`, `<PREFIX>_CACHE_DIR`.
- `atomicfile` — `WriteFile`, `WriteJSON`, `MarshalJSON`, `ReadJSON`; на Windows — повтор замены занятого файла и `ErrBusy`.
- `settings` — `Store[T]` с версией формата; испорченный файл или файл более новой версии не перезаписывается (`ErrBroken`, `ErrNewerVersion`).
- `smoke` — `Result` и `Report`: отчёт проверки запуска, первый исход побеждает.
- `autostart` — автозапуск на Linux по XDG, `Executable` с учётом `APPIMAGE`.
- `windowstate` — `Load`, `Save` и `Usable` для размера и положения окна.
