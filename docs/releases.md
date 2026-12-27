# Сборка и релизы

[Workflow GitHub Actions](../.github/workflows/build.yml) запускается при push в ветку, push тега `v*` и при pull request. Матрица проверок использует Linux и Windows. Версию Go workflow читает из `go.mod`, Node.js закреплён на 24.

## Проверки

1. `npm --prefix frontend ci` ставит зависимости из lock-файла.
2. `node --test frontend/tests/*.test.mjs` запускает тесты интерфейса. `npm --prefix frontend run build` проверяет типы Vue и собирает frontend в `frontend/dist`.
3. `go test ./...`, `go vet ./...` и `go build ./...` проверяют пакеты и сборку со встроенным интерфейсом.
4. На Linux дополнительно выполняются `bash -n install.sh`, `shellcheck install.sh` и `go test -race ./...`.

## Выпуск

Чтобы запустить публикацию, создайте и отправьте тег вида `v1.2.3` на коммит выпуска. Job публикации начинает работу после прохождения проверок и требует тег формата `vMAJOR.MINOR.PATCH`.

```sh
git tag v1.2.3
git push origin v1.2.3
```

Workflow собирает два бинарника, `vpnpanel` и `vpnpanelctl`, для Linux и Windows на amd64 и arm64. Сборка идёт с отключённым CGO. Тег передаётся линкеру как значение `vpnpanel/internal/buildinfo.Version`. Имена артефактов содержат ОС и архитектуру; Windows-файлы имеют расширение `.exe`.

В релиз также входят `install.sh` и `SHA256SUMS`. Вручную создавать релиз не требуется. После проверок workflow загружает файлы в черновик, проверяет их SHA-256 и публикует этот же релиз по ID как latest. Если релиз уже опубликован вручную, workflow добавляет недостающие файлы. При несовпадении сумм публикация останавливается без перезаписи файлов. Для публикации используется `GITHUB_TOKEN` с `contents: write`. Установщик и менеджер обновлений ожидают публичный доступ к релизу.

См. [развёртывание](deployment.md) и [обновления](updates.md).
