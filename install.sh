#!/usr/bin/env bash
set -Eeuo pipefail

REPO=alexeeeeeeey/VPNPanel
BIN=/opt/vpnpanel
CORE=/opt/vpnpanel-xray
CONF=/etc/vpnpanel
ENV_FILE=$CONF/panel.env
DATA=/var/lib/vpnpanel
UNIT=/etc/systemd/system/vpnpanel.service
SERVICE=vpnpanel.service
DOCS=https://github.com/$REPO/blob/main/docs

fail() { printf 'Ошибка: %s\n' "$*" >&2; exit 1; }

dependencies() {
    local tool
    for tool in curl unzip openssl sha256sum useradd flock; do
        command -v "$tool" >/dev/null && continue
        if command -v apt-get >/dev/null; then
            apt-get update
            DEBIAN_FRONTEND=noninteractive apt-get install -y ca-certificates curl unzip openssl coreutils passwd util-linux
        elif command -v dnf >/dev/null || command -v yum >/dev/null; then
            "$(command -v dnf || command -v yum)" install -y ca-certificates curl unzip openssl coreutils shadow-utils util-linux
        else
            fail "Не найдена команда $tool. Установите зависимости из docs/deployment.md."
        fi
        return
    done
}

fetch() {
    curl -q -fsSL --retry 3 --connect-timeout 15 --max-time 180 --proto '=https' --proto-redir '=https' "$@"
}

latest() {
    local url version
    url=$(fetch -I -o /dev/null -w '%{url_effective}' "https://github.com/$1/releases/latest") || return 1
    version=${url##*/}
    [[ $url == "https://github.com/$1/releases/tag/$version" && $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "Некорректный релиз $1."
    printf '%s' "$version"
}

download_panel() {
    local base cmd name digest
    version=$(latest "$REPO")
    base="https://github.com/$REPO/releases/download/$version"
    printf 'VPNPanel %s (%s)\n' "$version" "$arch"
    fetch "$base/SHA256SUMS" -o "$work/sums"
    for cmd in vpnpanel vpnpanelctl; do
        name=$cmd-linux-$arch
        fetch "$base/$name" -o "$work/$cmd"
        digest=$(awk -v name="$name" '$2 == name {print $1}' "$work/sums")
        verify "$digest" "$cmd"
        chmod 755 "$work/$cmd"
        [[ $("$work/$cmd" -version) == "$version" ]] || fail "Неверная версия $cmd."
    done
    "$work/vpnpanel" -help 2>&1 | grep -F -- "-check-install" >/dev/null || fail "Релиз $version ещё не поддерживает этот установщик."
}

verify() {
    [[ $1 =~ ^[[:xdigit:]]{64}$ ]] || fail "Нет однозначной SHA-256 для $2."
    (cd "$work" && printf '%s  %s\n' "$1" "$2" | sha256sum -c --status) || fail "Не совпадает SHA-256 для $2."
}

download_core() {
    local release archive base digest
    release=$(latest XTLS/Xray-core)
    archive=Xray-linux-64.zip
    if [[ $arch == arm64 ]]; then archive=Xray-linux-arm64-v8a.zip; fi
    base="https://github.com/XTLS/Xray-core/releases/download/$release/$archive"
    printf 'Xray %s и базы Geo\n' "$release"
    fetch "$base" -o "$work/core.zip"
    fetch "$base.dgst" -o "$work/core.dgst"
    digest=$(awk '$1 == "SHA2-256=" || $1 == "SHA256=" {print $2}' "$work/core.dgst")
    verify "$digest" core.zip
    mkdir -m 755 "$work/core"
    unzip -qj "$work/core.zip" xray geoip.dat geosite.dat -d "$work/core"
    chmod 755 "$work/core/xray"
    chmod 644 "$work/core/"*.dat
    [[ -s $work/core/geoip.dat && -s $work/core/geosite.dat ]] || fail 'В архиве отсутствуют базы Geo.'
    [[ $("$work/core/xray" version) == "Xray ${release#v} "* ]] || fail "Неверная версия Xray."
}

ask() {
    local answer
    printf '%s [%s]: ' "$1" "$2" >&2
    IFS= read -r answer </dev/tty || fail 'Для установки требуется терминал.'
    printf '%s' "${answer:-$2}"
}

# Only read literal KEY=value entries. Never execute panel.env as shell code.
setting() {
    if [[ ! -f $ENV_FILE ]]; then printf '%s' "$2"; return; fi
    awk -v key="$1=" -v fallback="$2" '
        index($0,key)==1 { value=substr($0,length(key)+1); count++ }
        END { if (count>1) exit 1; print count ? value : fallback }
    ' "$ENV_FILE" || fail "Параметр $1 задан несколько раз."
}

read_settings() {
    listen=$(setting VPNPANEL_LISTEN 127.0.0.1:8090)
    prefix=$(setting VPNPANEL_BASE_PATH /panel)
    database=$(setting VPNPANEL_DB "$DATA/panel.db")
    xray=$(setting VPNPANEL_XRAY "$CORE/xray")
    api=$(setting VPNPANEL_XRAY_API 127.0.0.1:10085)
    origin=""
    if [[ -f $CONF/public-origin ]]; then origin=$(cat "$CONF/public-origin"); fi
    origin=$(setting VPNPANEL_PUBLIC_ORIGIN "$origin")
    [[ $database =~ ^/[a-zA-Z0-9_./-]+$ ]] || fail 'Нужен абсолютный путь VPNPANEL_DB.'
    [[ $xray == "$CORE/xray" || -z $xray ]] || fail "VPNPANEL_XRAY должен быть пустым или $CORE/xray."
    if [[ -z $xray ]]; then api=''; fi
}

valid_port() {
    [[ $1 =~ ^[0-9]{1,5}$ ]] && ((10#$1 >= 1 && 10#$1 <= 65535))
}

validate_backend() {
    local octet='(0|[1-9][0-9]?|1[0-9]{2}|2[0-4][0-9]|25[0-5])'
    local loopback="^(127[.]${octet}[.]${octet}[.]$octet|\[::1\]):[0-9]+$"
    if [[ ! $listen =~ $loopback ]] || ! valid_port "${listen##*:}"; then
        fail 'Нужен адрес 127.x.x.x или [::1] с портом от 1 до 65535.'
    fi
    [[ -z $prefix || $prefix =~ ^(/[a-zA-Z0-9_-]+)+$ ]] || fail 'Некорректный путь панели.'
}

prompt_settings() {
    local host='' port=8090
    if [[ $origin =~ ^https://([^/]+):([0-9]+)$ ]]; then
        host=${BASH_REMATCH[1]}
        port=${BASH_REMATCH[2]}
    fi
    listen=$(ask 'Backend на loopback' "$listen")
    host=$(ask 'Внешний домен или IP, IPv6 в скобках [ ]' "$host")
    port=$(ask 'Внешний порт HTTPS' "$port")
    prefix=$(ask 'Путь панели (/ для корня)' "${prefix:-/}")
    [[ $prefix != / ]] || prefix=''
    [[ $host =~ ^([a-zA-Z0-9.-]+|\[[0-9a-fA-F:]+\])$ ]] || fail 'Укажите хост без схемы, порта и пути.'
    valid_port "$port" || fail 'Неверный HTTPS-порт.'
    origin="https://$host:$((10#$port))"
    leader_public=''
    if [[ ! -f $database ]]; then
        leader_public=$(ask 'Публичный ключ Ed25519 головной панели (Enter для своей панели или настройки позже)' '')
        [[ -z $leader_public || $leader_public =~ ^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=$ ]] || fail 'Нужен публичный ключ Ed25519 в Base64.'
    fi
}

prepare_config() {
    local proxy key_file inline_key
    if [[ -e $ENV_FILE ]]; then
        key_file=$(setting VPNPANEL_MTLS_PROXY_KEY_FILE '')
        inline_key=$(setting VPNPANEL_MTLS_PROXY_KEY '')
        [[ $key_file == "$CONF/access/proxy.key" && -z $inline_key ]] ||
            fail "Проверьте источник ключа прокси в $ENV_FILE."
        proxy=$(cat "$CONF/access/proxy.key")
        [[ $proxy =~ ^[[:xdigit:]]{64}$ ]] || fail 'Проверьте ключ прокси.'
        sed -E '/^$/d; /^VPNPANEL_(NODE_KEY|LISTEN|BASE_PATH|DB|XRAY|XRAY_API|PUBLIC_ORIGIN)=/d' "$ENV_FILE" > "$work/env"
    else
        [[ ! -e $CONF/access/proxy.key && ! -e $CONF/access/cli.headers && ! -e $UNIT ]] || fail "Установка неполная. Восстановите $ENV_FILE."
        proxy=$(openssl rand -hex 32)
        printf 'VPNPANEL_MTLS_PROXY_KEY_FILE=%s/access/proxy.key\n' "$CONF" > "$work/env"
    fi
    printf '\nVPNPANEL_LISTEN=%s\nVPNPANEL_BASE_PATH=%s\nVPNPANEL_DB=%s\nVPNPANEL_XRAY=%s\nVPNPANEL_XRAY_API=%s\nVPNPANEL_PUBLIC_ORIGIN=%s\n' \
        "$listen" "$prefix" "$database" "$xray" "$api" "$origin" >> "$work/env"
    printf '%s\n' "$proxy" > "$work/proxy"
    printf 'X-Panel-Proxy-Key: %s\nX-Panel-CLI: 1\n' "$proxy" > "$work/headers"
}

render_unit() {
    cat <<'UNIT'
[Unit]
Description=VPNPanel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=vpnpanel
Group=vpnpanel
WorkingDirectory=/var/lib/vpnpanel
EnvironmentFile=/etc/vpnpanel/panel.env
ExecStart=/opt/vpnpanel/vpnpanel -listen=${VPNPANEL_LISTEN} -db=${VPNPANEL_DB} -base-path=${VPNPANEL_BASE_PATH} -xray=${VPNPANEL_XRAY} -xray-api=${VPNPANEL_XRAY_API}
AmbientCapabilities=CAP_NET_BIND_SERVICE
Restart=on-failure
RestartSec=3
TimeoutStopSec=30
UMask=0077

[Install]
WantedBy=multi-user.target
UNIT
}

# Keep replaced files by rename until the new service answers. SQLite is never moved.
declare -a changed=()
committed=0
stopping=0
was_active=0
replace() {
    local source=$1 target=$2 old="$work/old-${#changed[@]}"
    if [[ -e $target || -L $target ]]; then mv -T -- "$target" "$old"; fi
    changed+=("$target")
    if [[ -n $source ]]; then mv -T -- "$source" "$target"; fi
}

cleanup() {
    local code=$? i path
    trap - EXIT INT TERM
    if ((stopping && !committed)); then
        printf 'Установка прервана. Возвращаю прежнее состояние службы.\n' >&2
        systemctl stop "$SERVICE" || true
        for ((i=${#changed[@]}-1;i>=0;i--)); do
            path=${changed[i]}
            if [[ -e $path || -L $path ]]; then mv -T -- "$path" "$work/rejected-$i"; fi
            if [[ -e $work/old-$i || -L $work/old-$i ]]; then mv -T -- "$work/old-$i" "$path"; fi
        done
        systemctl daemon-reload
        if ((was_active)); then systemctl start "$SERVICE"; fi
    fi
    rm -rf -- "${work:?}"
    exit "$code"
}

panel_get() {
    curl -q -gfs --noproxy '*' --max-time 2 -H "@$CONF/access/cli.headers" "http://$listen$prefix/api/$1"
}

wait_ready() {
    local attempt status runtime
    for ((attempt=0; attempt<20; attempt++)); do
        if systemctl is-active --quiet "$SERVICE" &&
            status=$(panel_get status) &&
            [[ $require_running == 0 || $status == *'"xray_state":"running"'* ]] &&
            [[ $status == *'"node_id":'* && ( -z $version || $status == *"\"version\":\"$version\""* ) ]]; then
            if ((!require_running)); then return 0; fi
            # The supervisor checks for early process exits every four seconds.
            sleep 5
            if runtime=$(panel_get runtime) && [[ $runtime == *'"state":"running"'* && $runtime != *'"error":'* ]]; then
                return 0
            fi
            break
        fi
        sleep 1
    done
    fail 'Панель или Xray не готовы по /api/status. Проверьте journalctl -u vpnpanel.'
}

main() {
    [[ $EUID -eq 0 && $(uname -s) == Linux ]] || fail 'Нужны Linux и права root.'
    [[ -d /run/systemd/system ]] || fail 'Нужен работающий systemd.'
    command -v systemd-run >/dev/null || fail 'Нужен работающий systemd.'
    (($# <= 1)) || fail 'Использование: install.sh [--update-xray]'
    case "${1:-}" in
        '') update_only=0 ;;
        --update-xray) update_only=1 ;;
        *) fail 'Использование: install.sh [--update-xray]' ;;
    esac
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) fail 'Поддерживаются только amd64 и arm64.' ;;
    esac
    dependencies
    umask 022
    mkdir -p /opt /usr/local/bin
    umask 077
    exec 9>/run/vpnpanel-install.lock
    flock -n 9 || fail 'Установка уже выполняется.'
    work=$(mktemp -d /opt/.vpnpanel-install.XXXXXXXX)
    trap cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    version=''
    read_settings
    render_unit > "$work/unit"
    chmod 644 "$work/unit"
    local managed=0 require_running=0 status dropin
    if cmp -s "$work/unit" "$UNIT"; then
        managed=1
    elif [[ -e $UNIT ]]; then
        sed '/^AmbientCapabilities=/d; s|^ExecStart=.*|ExecStart=/opt/vpnpanel/vpnpanel -db /var/lib/vpnpanel/panel.db -listen 127.0.0.1:8090 -base-path "/panel" -xray "/usr/local/bin/xray" -xray-api "127.0.0.1:10085"|' "$work/unit" |
            cmp -s - "$UNIT" || fail "Нестандартная служба $UNIT. Перенесите её параметры в panel.env по docs/deployment.md."
    fi
    for dropin in "$UNIT.d/"*.conf; do
        [[ -e $dropin ]] || continue
        [[ $dropin == "$UNIT.d/bind-low-ports.conf" ]] || fail "Проверьте настройки $dropin."
        printf '[Service]\nAmbientCapabilities=CAP_NET_BIND_SERVICE\n' | cmp -s - "$dropin" || fail "Изменён $dropin."
    done
    if [[ -n $xray && ( -e $CORE || -L $CORE ) ]]; then
        [[ $managed == 1 && -d $CORE && ! -L $CORE ]] || fail "Каталог $CORE уже занят."
    fi
    if [[ $update_only == 0 && ( -e /usr/local/bin/vpnpanelctl || -L /usr/local/bin/vpnpanelctl ) ]]; then
        [[ $(readlink /usr/local/bin/vpnpanelctl) == "$BIN/vpnpanelctl" ]] || fail 'Путь /usr/local/bin/vpnpanelctl занят.'
    fi
    if [[ -f $UNIT && -n $xray ]]; then
        validate_backend
        if systemctl is-active --quiet "$SERVICE" && status=$(panel_get status) && [[ $status == *'"xray_state":"running"'* ]]; then require_running=1; fi
    fi
    if ((update_only)); then
        [[ $managed == 1 && -n $xray && -f $ENV_FILE ]] || fail 'Сначала установите панель с управляемым Xray.'
        systemctl is-active --quiet "$SERVICE" || fail 'Для обновления Xray запустите службу панели.'
    else
        prompt_settings
        validate_backend
        prepare_config
        download_panel
    fi
    if [[ -n $xray ]]; then
        if systemctl is-active --quiet xray.service; then
            printf 'Отдельный xray.service работает. Проверьте, что его порты не заняты конфигом панели.\n' >&2
        fi
        download_core
    fi

    if ! id vpnpanel >/dev/null 2>&1; then
        useradd --system --user-group --home-dir "$DATA" --shell /usr/sbin/nologin vpnpanel
    fi
    install -d -o vpnpanel -g vpnpanel -m 755 "$BIN"
    install -d -o vpnpanel -g vpnpanel -m 700 "$DATA"
    install -d -m 755 "$CONF"
    if systemctl is-active --quiet "$SERVICE"; then was_active=1; fi
    stopping=1
    if [[ -f $UNIT ]]; then systemctl stop "$SERVICE"; fi
    if ((!update_only)); then
        "$work/vpnpanel" -check-install -listen="$listen" -xray-api="$api" -base-path="$prefix" -connection-url="$origin$prefix"
        install -d -o root -g vpnpanel -m 750 "$CONF/access"
        chown root:vpnpanel "$work/proxy"
        chmod 640 "$work/proxy"
        chown vpnpanel:vpnpanel "$work/vpnpanel"
        replace "$work/proxy" "$CONF/access/proxy.key"
        replace "$work/headers" "$CONF/access/cli.headers"
        replace "$work/env" "$ENV_FILE"
        if [[ -f $CONF/public-origin ]]; then replace '' "$CONF/public-origin"; fi
        replace "$work/unit" "$UNIT"
        if [[ -f $UNIT.d/bind-low-ports.conf ]]; then replace '' "$UNIT.d/bind-low-ports.conf"; fi
        replace "$work/vpnpanel" "$BIN/vpnpanel"
        replace "$work/vpnpanelctl" "$BIN/vpnpanelctl"
        ln -s "$BIN/vpnpanelctl" "$work/cli"
        replace "$work/cli" /usr/local/bin/vpnpanelctl
    fi
    if [[ -n $xray ]]; then replace "$work/core" "$CORE"; fi
    systemctl daemon-reload
    systemctl start "$SERVICE"
    wait_ready
    if ((update_only)); then
        committed=1
        printf 'Xray и Geo обновлены. Панель отвечает.\n'
        return
    fi
    local code
    code=$(systemd-run --quiet --wait --pipe --collect --uid=vpnpanel \
        --property="EnvironmentFile=$ENV_FILE" --property="WorkingDirectory=$DATA" --property=UMask=0077 \
        "$BIN/vpnpanel" -db="$database" -base-path="$prefix" -connection-url="$origin$prefix" -save-connection-url -trust-leader="$leader_public")
    [[ -n $code ]] || fail 'Не удалось создать строку подключения.'
    systemctl enable --quiet "$SERVICE"
    committed=1
    printf '\nVPNPanel %s работает на %s%s\nВнешний URL: %s%s/\n' "$version" "$listen" "$prefix" "$origin" "$prefix"
    printf 'Настройки: %s\nБаза: %s\n' "$ENV_FILE" "$database"
    printf 'Подключение узла:\n%s\n' "$code"
    printf 'nginx и mTLS: %s/access.md\n' "$DOCS"
    if [[ -n $xray ]]; then printf 'Xray и статистика: %s/templates.md\n' "$DOCS"; fi
    printf 'Аварийное восстановление: на личном компьютере выполните vpnpanel recovery keygen. Инструкция: %s/recovery.md\n' "$DOCS"
}

main "$@"
