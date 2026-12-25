#!/bin/bash
# The boot menu of the StrataOS ISO, in the 8 languages of the web interface
# (build-iso.sh runs it in its container, script-test.sh on fixtures):
#   boot-menu.sh <dir>
# <dir> holds Debian's grub.cfg (and on amd64 its isolinux menu.cfg, gtk.cfg
# and spkgtk.cfg); it receives grub.new (and menu.cfg, strata.cfg, gtk.cfg,
# spkgtk.cfg changed in place).
#
# The first screen is the language: "StrataOS - English", "StrataOS -
# Français"… (the default language first), then Debian's own entries,
# unchanged. Each language opens the StrataOS entries in that language; they
# start the installer in it (language=, country=, locale=, keymap= on the
# kernel command line), so Debian's own screens use Debian's translations and
# the StrataOS questions (*.templates) their Description-<lang> fields. The
# installed system gets that locale: the console screen, the login prompts
# and the first web setup start in that language.
#
# Environment: VERSION, ARCH (amd64, arm64), KDIR (install.amd, install.a64),
# DEFAULT_LANG (one of LANGS), DEFAULT (install, mirror, datadisks, restore),
# T_GRUB, T_ISO (timers), EXTRA_ARGS (test boot args), LOCALE_OVERRIDE and
# KEYMAP_OVERRIDE (ISO_LOCALE, ISO_KEYMAP: used for the default language).
# With BOOT_MENU_LIB=1 it only defines the tables (script-test.sh).

LANGS="en fr es de it pt nl zh"
ENTRIES="install mirror datadisks restore"

# lang_info <lang>: NAME (UTF-8, GRUB), ANAME (ASCII, isolinux), and what the
# installer gets: DI (debian-installer/language), COUNTRY, LOCALE, KEYMAP.
# Portuguese is the Brazilian one, like the web interface. KEYMAP must be one
# of the choices of the installer's keyboard-configuration/xkb-keymap
# (Choices-C of console-setup-udeb): any other value is replaced by the first
# choice, "us" (French is "fr(latin9)", plain "fr" is not one).
lang_info() {
  case "$1" in
    en) NAME="English" ANAME="English" DI=en COUNTRY=US LOCALE=en_US.UTF-8 KEYMAP=us ;;
    fr) NAME="Français" ANAME="Francais" DI=fr COUNTRY=FR LOCALE=fr_FR.UTF-8 KEYMAP='fr(latin9)' ;;
    es) NAME="Español" ANAME="Espanol" DI=es COUNTRY=ES LOCALE=es_ES.UTF-8 KEYMAP=es ;;
    de) NAME="Deutsch" ANAME="Deutsch" DI=de COUNTRY=DE LOCALE=de_DE.UTF-8 KEYMAP=de ;;
    it) NAME="Italiano" ANAME="Italiano" DI=it COUNTRY=IT LOCALE=it_IT.UTF-8 KEYMAP=it ;;
    pt) NAME="Português (Brasil)" ANAME="Portugues (Brasil)" DI=pt_BR COUNTRY=BR LOCALE=pt_BR.UTF-8 KEYMAP=br ;;
    nl) NAME="Nederlands" ANAME="Nederlands" DI=nl COUNTRY=NL LOCALE=nl_NL.UTF-8 KEYMAP=us ;;
    zh) NAME="中文（简体）" ANAME="Chinese (Simplified)" DI=zh_CN COUNTRY=CN LOCALE=zh_CN.UTF-8 KEYMAP=us ;;
    *) return 1 ;;
  esac
}

# texts <lang>: the labels of the StrataOS entries. @V@ is the version, #
# the seconds left (isolinux). At most about 40 characters: the GRUB menu
# cuts longer labels. Plain words, the same as the guide.
texts() {
  case "$1" in
    en) L_INSTALL="Install StrataOS @V@" L_MIRROR="StrataOS - system mirrored on two disks"
        L_DATA="StrataOS - system on the data disks" L_RESTORE="Restore a StrataOS system backup"
        L_BACK="Back to the languages"
        L_AUTO="Installing StrataOS in # second{,s}... (press a key to choose)" ;;
    fr) L_INSTALL="Installer StrataOS @V@" L_MIRROR="StrataOS - système en miroir (2 disques)"
        L_DATA="StrataOS - système sur disques de données" L_RESTORE="Restaurer une sauvegarde de StrataOS"
        L_BACK="Retour aux langues"
        L_AUTO="Installation de StrataOS dans # seconde{,s}... (une touche pour choisir)" ;;
    es) L_INSTALL="Instalar StrataOS @V@" L_MIRROR="StrataOS - sistema en espejo (2 discos)"
        L_DATA="StrataOS - sistema en los discos de datos" L_RESTORE="Restaurar una copia del sistema StrataOS"
        L_BACK="Volver a los idiomas"
        L_AUTO="Instalando StrataOS en # segundo{,s}... (pulse una tecla para elegir)" ;;
    de) L_INSTALL="StrataOS @V@ installieren" L_MIRROR="StrataOS - System gespiegelt (2 Platten)"
        L_DATA="StrataOS - System auf den Datenplatten" L_RESTORE="StrataOS-Systemsicherung wiederherstellen"
        L_BACK="Zurück zu den Sprachen"
        L_AUTO="StrataOS wird in # Sekunde{,n} installiert... (Taste drücken zum Auswählen)" ;;
    it) L_INSTALL="Installa StrataOS @V@" L_MIRROR="StrataOS - sistema in mirror (2 dischi)"
        L_DATA="StrataOS - sistema sui dischi dati" L_RESTORE="Ripristina un backup di StrataOS"
        L_BACK="Torna alle lingue"
        L_AUTO="Installazione di StrataOS tra # secondo{,i}... (premi un tasto per scegliere)" ;;
    pt) L_INSTALL="Instalar StrataOS @V@" L_MIRROR="StrataOS - sistema espelhado (2 discos)"
        L_DATA="StrataOS - sistema nos discos de dados" L_RESTORE="Restaurar um backup do StrataOS"
        L_BACK="Voltar aos idiomas"
        L_AUTO="Instalando StrataOS em # segundo{,s}... (pressione uma tecla para escolher)" ;;
    nl) L_INSTALL="StrataOS @V@ installeren" L_MIRROR="StrataOS - systeem gespiegeld (2 schijven)"
        L_DATA="StrataOS - systeem op de gegevensschijven" L_RESTORE="Systeemback-up van StrataOS terugzetten"
        L_BACK="Terug naar de talen"
        L_AUTO="StrataOS wordt over # seconde{,n} geïnstalleerd... (druk op een toets om te kiezen)" ;;
    zh) L_INSTALL="安装 StrataOS @V@" L_MIRROR="StrataOS - 系统镜像到两块磁盘"
        L_DATA="StrataOS - 系统位于数据盘" L_RESTORE="恢复 StrataOS 系统备份"
        L_BACK="返回语言选择"
        L_AUTO="将在 # 秒后安装 StrataOS…（按任意键选择）" ;;
    *) return 1 ;;
  esac
}

# label <lang> <entry>: the label of an entry in that language.
label() {
  texts "$1"
  case "$2" in
    install) printf '%s' "${L_INSTALL//@V@/$VERSION}" ;;
    mirror) printf '%s' "$L_MIRROR" ;;
    datadisks) printf '%s' "$L_DATA" ;;
    restore) printf '%s' "$L_RESTORE" ;;
    back) printf '%s' "$L_BACK" ;;
    auto) printf '%s' "$L_AUTO" ;;
  esac
}

# ascii <text> <fallback>: for isolinux (ASCII only): transliterated, or the
# English text when nothing readable is left (Chinese).
ascii() {
  local a
  a=$(printf '%s' "$1" | LC_ALL=C.UTF-8 iconv -f UTF-8 -t ASCII//TRANSLIT 2>/dev/null) || a=""
  case "$a" in *\?*|"") printf '%s' "$2" ;; *) printf '%s' "$a" ;; esac
}

# preseed <entry>: the preseed file of an entry.
preseed() {
  case "$1" in
    install) echo preseed.cfg ;;
    *) echo "preseed-$1.cfg" ;;
  esac
}

# args <lang> <entry>: the kernel command line of an entry.
args() {
  lang_info "$1"
  if [ "$1" = "$DEFAULT_LANG" ]; then
    [ -n "${LOCALE_OVERRIDE:-}" ] && LOCALE=$LOCALE_OVERRIDE
    [ -n "${KEYMAP_OVERRIDE:-}" ] && KEYMAP=$KEYMAP_OVERRIDE
  fi
  # arm64 machines often install on a serial console, where only English can
  # be shown: another installer language would be refused and asked,
  # stopping the automatic installation. The installed system still gets
  # the chosen locale (and the web setup its language).
  [ "$ARCH" = arm64 ] && DI=en
  printf 'preseed/file=/cdrom/strata/%s auto=true priority=critical language=%s country=%s locale=%s keymap=%s%s' \
    "$(preseed "$2")" "$DI" "$COUNTRY" "$LOCALE" "$KEYMAP" "${EXTRA_ARGS:+ $EXTRA_ARGS}"
}

# order: the default language first, then the others; inside a language the
# default entry first.
lang_order() { echo "$DEFAULT_LANG"; for l in $LANGS; do [ "$l" = "$DEFAULT_LANG" ] || echo "$l"; done; }
entry_order() { echo "$DEFAULT"; for e in $ENTRIES; do [ "$e" = "$DEFAULT" ] || echo "$e"; done; }

if [ "${BOOT_MENU_LIB:-}" = 1 ]; then return 0; fi
set -euo pipefail

D=${1:?usage: boot-menu.sh <dir>}
lang_info "$DEFAULT_LANG" >/dev/null || { echo "unknown language $DEFAULT_LANG"; exit 1; }
case " $ENTRIES " in *" $DEFAULT "*) ;; *) echo "unknown entry $DEFAULT"; exit 1 ;; esac

# --- UEFI (GRUB): UTF-8 labels -----------------------------------------------
# Top level: one submenu per language, then Debian's entries. The default is
# the default entry of the default language ("0>0"): test images start it
# after T_GRUB seconds, a release image (T_GRUB=-1) waits for a keypress.
theme=$(awk '/^menuentry|^submenu/ {exit} /^[[:space:]]*set theme=/' "$D/grub.cfg")
{
  printf 'set default="0>0"\nset timeout=%s\n' "$T_GRUB"
  for l in $(lang_order); do
    lang_info "$l"
    printf 'submenu "StrataOS - %s" {\n' "$NAME"
    [ -n "$theme" ] && printf '%s\n' "$theme"
    for e in $(entry_order); do
      printf '    menuentry "%s" {\n        set background_color=black\n        linux    /%s/vmlinuz vga=788 %s --- quiet loglevel=3\n        initrd   /%s/initrd.gz\n    }\n' \
        "$(label "$l" "$e")" "$KDIR" "$(args "$l" "$e")" "$KDIR"
    done
    printf '}\n'
  done
} > "$D/strata-grub.cfg"
awk -v f="$D/strata-grub.cfg" '!done && /^(menuentry|submenu)/ {while ((getline line < f) > 0) print line; done=1} {print}' "$D/grub.cfg" > "$D/grub.new"
rm -f "$D/strata-grub.cfg"
grep -q "strata/preseed.cfg" "$D/grub.new"

[ "$ARCH" = amd64 ] || exit 0

# --- BIOS (isolinux): ASCII labels -------------------------------------------
# One submenu per language ("menu begin"), the default language first (the
# cursor starts on it), then Debian's entries. Debian arms a 30 s timer that
# starts the speech-synthesis installer: it starts the default StrataOS entry
# after T_ISO tenths of a second instead (0: no timer, release images).
sed -i "/^default installgui/d; /menu default/d" "$D/gtk.cfg"
A_AUTO=$(ascii "$(label "$DEFAULT_LANG" auto)" "$(label en auto)")
sed -i "s/^timeout 300/timeout ${T_ISO}/; s|^ontimeout .*|ontimeout /install.amd/vmlinuz vga=788 initrd=/install.amd/initrd.gz $(args "$DEFAULT_LANG" "$DEFAULT") --- quiet loglevel=3|; s/^menu autoboot .*/menu autoboot ${A_AUTO}/" "$D/spkgtk.cfg"
sed -i "s/^include gtk.cfg/include strata.cfg\ninclude gtk.cfg/; s/Debian GNU\/Linux installer menu/StrataOS ${VERSION}: Language \/ Langue \/ Sprache \/ Idioma/" "$D/menu.cfg"
std=""
grep -q '^include stdmenu.cfg' "$D/menu.cfg" && std=1
: > "$D/strata.cfg"
for l in $(lang_order); do
  lang_info "$l"
  {
    printf 'menu begin strata-%s\n\tmenu label StrataOS - %s\n\tmenu title StrataOS %s - %s\n' "$l" "$ANAME" "$VERSION" "$ANAME"
    [ -n "$std" ] && printf '\tinclude stdmenu.cfg\n'
    for e in $(entry_order); do
      printf '\tlabel strata-%s-%s\n\t\tmenu label %s\n' "$l" "$e" "$(ascii "$(label "$l" "$e")" "$(label en "$e")")"
      [ "$l" = "$DEFAULT_LANG" ] && [ "$e" = "$DEFAULT" ] && printf '\t\tmenu default\n'
      printf '\t\tkernel /install.amd/vmlinuz\n\t\tappend vga=788 initrd=/install.amd/initrd.gz %s --- quiet loglevel=3\n' "$(args "$l" "$e")"
    done
    printf '\tlabel strata-%s-back\n\t\tmenu label %s\n\t\tmenu exit\nmenu end\n' "$l" "$(ascii "$(label "$l" back)" "$(label en back)")"
  } >> "$D/strata.cfg"
done
# isolinux labels are ASCII.
! LC_ALL=C grep -q "[^[:print:][:space:]]" "$D/strata.cfg"
