# Командная строка

`vpnpanelctl` использует алиасы из `~/.ssh/config`, включая `User`, `Port`, ключи и `ProxyJump`. На узле нужны запущенная панель и `curl` с `--fail-with-body`. SSH работает в `BatchMode`, без интерактивного ввода пароля.

Локальный файл `/etc/vpnpanel/access/cli.headers` на сервере содержит:

```text
X-Panel-Proxy-Key: REPLACE_WITH_64_HEX_CHARACTERS
X-Panel-CLI: 1
```

Ключ совпадает с ключом прокси backend. Файл читается удалённым `curl` через SSH и доступен только доверенному пользователю (`0600`). Клиентский закрытый ключ браузера для CLI не нужен.

```sh
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers state
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers user-add 'Петя'
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers user-disable USER_ID
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers user-enable USER_ID
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers template-save server 'Основной' ./server.json
vpnpanelctl -host nl-1 -base-path /panel -auth-file /etc/vpnpanel/access/cli.headers render client ./client.json USER_ID
```

`USER_ID` — внутренний `id` пользователя из `state`, не UUID подключения и не Sub ID. Вместо файла шаблона можно передать `-` и читать stdin. Ответы — JSON, ошибка даёт ненулевой код выхода. `-port` задаёт порт backend на удалённом узле; SSH-порт берётся из OpenSSH-конфига.


## Как выполняется команда

1. `vpnpanelctl` разбирает команду, проверяет SSH-алиас, номер порта, префикс, путь файла заголовков и аргументы.
2. Вызывает системный OpenSSH с `-T` и `BatchMode=yes`. На сервере `curl` обращается к `127.0.0.1:<port><base-path>/api/…` и читает заголовки из указанного файла.
3. Для запросов с телом JSON передаётся по stdin. Удалённый `curl` добавляет `X-Panel-Request: 1`, выводит ответ в stdout, а сообщения об ошибках попадают в stderr.

Порт по умолчанию — `8090`, базовый путь по умолчанию пуст. Для установки через `install.sh` явно передавайте `-auth-file /etc/vpnpanel/access/cli.headers` и выбранный префикс. Убедитесь, что SSH-пользователь может прочитать файл. CLI обращается к IPv4 loopback, поэтому backend для этого способа доступа должен слушать на `127.0.0.1`.

`state` читает пользователей и библиотеку. `user-add` создаёт активного пользователя без срока и квоты. `user-enable` и `user-disable` меняют состояние по внутреннему ID. Дополнительный аргумент `ID` у `template-save` позволяет обновить существующий шаблон. Для `render client` укажите пользователя, для `render server` берётся локальный список пользователей на целевом узле.

Исходники — [точка входа](../cmd/vpnpanelctl/main.go), [команды](../internal/cli/request.go) и [вызов SSH](../internal/cli/ssh.go). См. [доступ к панели](access.md) и [HTTP API](http-api.md).
