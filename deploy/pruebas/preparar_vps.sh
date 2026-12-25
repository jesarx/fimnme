#!/bin/sh
# FIMNME — cuentas y postulaciones de prueba en el VPS.
# Software libre bajo la licencia GNU GPL v3.0; véase el archivo LICENSE.
#
# Corre la herramienta de pruebas (deploy/pruebas) en el servidor. Lo llaman
# «make postulaciones-de-prueba», «make jurado-de-prueba» y
# «make programacion-de-prueba», que suben antes el binario junto a este guion.
# Uso: preparar_vps.sh CONTRASEÑA [revision|jurado|programacion]
#
# No detiene el servicio: las postulaciones se le envían por HTTP, en el puerto
# que diga su configuración.

set -eu

if [ "$(id -u)" -ne 0 ]; then
    echo "Este guion debe ejecutarse como root (use sudo)." >&2
    exit 1
fi

if [ -z "${1:-}" ]; then
    echo "Falta la contraseña de las cuentas de prueba." >&2
    exit 2
fi

origen=$(dirname "$0")
configuracion=/etc/fimnme/fimnme-web.env

# El último valor de una variable de la configuración, sin comillas. No se
# ejecuta el archivo con «.»: el formato de systemd admite valores que el
# intérprete de órdenes no.
valor() {
    if [ -f "$configuracion" ]; then
        sed -n "s/^$1=//p" "$configuracion" | tail -n 1 | tr -d "\"'"
    fi
}
puerto=$(valor FIMNME_PORT)
direccion=$(valor FIMNME_SERVE)
datos=$(valor FIMNME_DATOS)
if [ -z "$direccion" ] || [ "$direccion" = 0.0.0.0 ]; then
    direccion=127.0.0.1
fi

# El usuario del servicio debe poder ejecutar el binario, y es quien abre la
# base: como root quedarían archivos que el servicio no podría escribir.
temporal=$(mktemp -d)
trap 'rm -f "$temporal/fimnme-pruebas" "$origen/fimnme-pruebas"; rmdir "$temporal"' EXIT
chmod 0755 "$temporal"
install -m 0755 "$origen/fimnme-pruebas" "$temporal/fimnme-pruebas"
runuser -u fimnme -- "$temporal/fimnme-pruebas" --datos "${datos:-/var/lib/fimnme}" \
    --url "http://$direccion:${puerto:-8080}" --clave "$1" --etapa "${2:-revision}"
