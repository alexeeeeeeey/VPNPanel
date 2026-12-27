# Командная строка

Для [аварийного восстановления](recovery.md) используйте `vpnpanel recovery` на доверенном компьютере и на узле через SSH. Команды узла работают с локальной базой даже при остановленной панели.

`vpnpanelctl` использует алиасы из `~/.ssh/config`, включая `User`, `Port`, ключи и `ProxyJump`. На узле нужны запущенная панель и `curl` с `--fail-with-body`. SSH работает в `BatchMode`, без интерактивного ввода пароля.

Локальный файл `/etc/vpnpanel/access/cli.headers` на сервере содержит:

```text
X-Panel-Proxy-Key: REPLACE_WITH_64_HEX_CHARACTERS
X-Panel-CLI: 1
```

Ключ совпадает с ключом прокси backend. Файл читается удалённым `curl` через SSH и доступен только доверенному пользователю (`0600`). Клиентский закрытый ключ браузера для CLI не нужен.

```sh
vpnpanelctl -host nl-1 state
vpnpanelctl -host nl-1 user-add 'Петя'
vpnpanelctl -host nl-1 user-disable USER_ID
vpnpanelctl -host nl-1 user-enable USER_ID
vpnpanelctl -host nl-1 template-save server 'Основной' ./server.json
vpnpanelctl -host nl-1 render client ./client.json USER_ID
```

Команда `template-save server` сохраняет запись в библиотеке. Чтобы изменить рабочий конфиг конкретного узла, используйте раздел «Конфиг Xray» или `PUT /api/xray-config`. Для `render` и `template-save` CLI проверяет предел 2 МиБ после упаковки исходника в JSON-запрос.

`USER_ID` обозначает внутренний `id` пользователя из `state`, не UUID подключения и не Sub ID. Вместо файла шаблона можно передать `-` и читать stdin. CLI выводит ответ в JSON и возвращает ненулевой код при ошибке. Параметр `-port` задаёт порт backend на удалённом узле. SSH-порт берётся из OpenSSH-конфига.


## Как выполняется команда

1. `vpnpanelctl` разбирает команду, проверяет SSH-алиас, номер порта, префикс, путь файла заголовков и аргументы.
2. Вызывает системный OpenSSH с `-T` и `BatchMode=yes`. На сервере `curl` обращается к `127.0.0.1:<port><base-path>/api/…` и читает заголовки из указанного файла.
3. Для запросов с телом JSON передаётся по stdin. Удалённый `curl` добавляет `X-Panel-Request: 1`, выводит ответ в stdout, а сообщения об ошибках попадают в stderr.

По умолчанию CLI обращается к `127.0.0.1:8090/panel` на удалённом сервере. Для другого адреса укажите параметры backend из `panel.env`. Например, для IPv6 и корня сайта используйте `vpnpanelctl -host nl-1 -addr ::1 -port 8091 -base-path / state`.

Установщик создаёт `/etc/vpnpanel/access/cli.headers` с правами `0600` для root. Для другого SSH-пользователя укажите через `-auth-file` защищённый файл заголовков, доступный этому пользователю. Владение файлом даёт административный доступ.

`state` читает пользователей и библиотеку. `user-add` создаёт активного пользователя без срока и квоты. `user-enable` и `user-disable` меняют состояние по внутреннему ID. Дополнительный аргумент `ID` у `template-save` позволяет обновить существующий шаблон. Для `render client` укажите пользователя, для `render server` берётся локальный список пользователей на целевом узле.

Исходники — [точка входа](../cmd/vpnpanelctl/main.go), [команды](../internal/cli/request.go) и [вызов SSH](../internal/cli/ssh.go). См. [доступ к панели](access.md) и [HTTP API](http-api.md).
