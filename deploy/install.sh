#!/usr/bin/env bash
# Installs OwnMail with Docker on a server, step by step. See
# docs/Docker.md#the-install-script.
#
#   curl -fsSLO https://raw.githubusercontent.com/ownlabs-dev/ownmail/main/deploy/install.sh
#   sudo bash install.sh        check the server, ask, install
#   bash install.sh --check     only check the server; changes nothing
#
# It first checks whether the server can send mail (public address on
# blocklists, outgoing port 25, reverse DNS, free ports), asks for the mail
# server's name, installs Docker if it is missing and starts the
# docker-compose.yml of the newest release in /opt/ownmail. Nothing is
# changed before the summary is confirmed.
#
# Everything is in functions and main runs on the last line, so a download
# that broke off does nothing. deploy/install_test.sh sources this file.
set -euo pipefail

REPO=ownlabs-dev/ownmail
COMPOSE_DIR=/opt/ownmail
HEALTH_URL=http://127.0.0.1:8080/api/setup
DOCS=https://github.com/$REPO/blob/main/docs
PORTS="25 80 443 465 587 993 4190"
# The lists OwnMail itself looks its addresses up in (filter.SenderZones).
ZONES="zen.spamhaus.org bl.spamcop.net psbl.surriel.com bl.mailspike.net"

MODE=install MAIL_HOST="" EMAIL="" YES=false
IP4="" IP6="" PTR="" VERSION="" WORK=""
PROBLEMS=0

# --- output and questions -----------------------------------------------------

if [ -t 1 ]; then B=$'\e[1m' G=$'\e[32m' Y=$'\e[33m' R=$'\e[31m' N=$'\e[0m'; else B="" G="" Y="" R="" N=""; fi
title() { printf '\n%s%s%s\n' "$B" "$*" "$N"; }
ok() { printf '  %s✓%s %s\n' "$G" "$N" "$*"; }
warn() { printf '  %s!%s %s\n' "$Y" "$N" "$*"; }
bad() { printf '  %s✗%s %s\n' "$R" "$N" "$*"; }
info() { printf '    %s\n' "$*"; }
die() { printf '\n%sStopped:%s %s\n' "$R" "$N" "$*" >&2; exit 1; }

# ask QUESTION DEFAULT: the answer in REPLY. Reads the terminal, so it also
# works when the script itself comes in over a pipe.
ask() {
	local hint=""
	[ -z "$2" ] || hint=" [$2]"
	{ exec 3<>/dev/tty; } 2>/dev/null || die "there is no terminal to ask on. Give the answers as options (see --help)."
	printf '%s%s: ' "$1" "$hint" >&3
	IFS= read -r REPLY <&3 || die "no answer."
	exec 3>&-
	REPLY=${REPLY:-$2}
}

# confirm QUESTION y|n: --yes takes the default.
confirm() {
	if $YES; then [ "$2" = y ]; return; fi
	while :; do
		ask "$1 (y/n)" "$2"
		case "$REPLY" in [yY] | [yY][eE][sS]) return 0 ;; [nN] | [nN][oO]) return 1 ;; esac
	done
}

have() { command -v "$1" >/dev/null 2>&1; }

usage() {
	cat <<USAGE
Installs OwnMail on this server.

  sudo bash install.sh [options]

  --check            only check the server, change nothing
  --hostname NAME    the mail server's name, e.g. mail.example.com
  --email ADDRESS    contact for the certificates
  --yes              ask nothing; stops if the server has a problem
  --help             this text
USAGE
}

# --- looking things up --------------------------------------------------------

fetch() { curl -fsSL --proto '=https' --connect-timeout 10 --max-time 300 --retry 2 "$@"; }

valid_ip4() {
	local o
	[[ $1 =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] || return 1
	for o in ${1//./ }; do [ "$((10#$o))" -le 255 ] || return 1; done
}

# public_ip 4|6: the address other servers see.
public_ip() {
	local url ip
	for url in https://icanhazip.com https://api64.ipify.org; do
		ip=$(curl -fsS "-$1" --proto '=https' --max-time 8 "$url" 2>/dev/null | tr -d '[:space:]') || continue
		if [ "$1" = 4 ]; then
			if valid_ip4 "$ip"; then echo "$ip"; return; fi
		elif [[ $ip =~ ^[0-9a-fA-F:]+$ && $ip == *:*:* ]]; then
			echo "$ip"
			return
		fi
	done
	return 1
}

# lookup4 NAME / lookup6 NAME: its addresses, one per line; nothing if none.
lookup4() { { getent ahostsv4 "$1" || true; } | awk '{print $1}' | sort -u; }
lookup6() { { getent ahostsv6 "$1" || true; } | awk '$1 !~ /^::ffff:/ {print $1}' | sort -u; }
reverse_name() { { getent hosts "$1" || true; } | awk 'NR==1 {sub(/\.$/, "", $2); print tolower($2)}'; }

# listed IP ZONE: prints "listed CODES", "clean" or "unknown". Answers in
# 127.255.255.0/24 mean the list refused the question. getent cannot tell
# "not listed" from "no answer", so a list only counts as clean when it
# also finds 127.0.0.2, the entry every list keeps for testing (RFC 5782);
# lists that turn away the hoster's resolver fail that.
listed() {
	local rev codes
	rev=$(awk -F. '{print $4"."$3"."$2"."$1}' <<<"$1")
	codes=$(lookup4 "$rev.$2." | { grep '^127\.' || true; } | { grep -v '^127\.255\.255\.' || true; } | paste -sd' ' -)
	if [ -n "$codes" ]; then echo "listed $codes"; return; fi
	codes=$(lookup4 "2.0.0.127.$2.")
	if [[ $codes == 127.* && $codes != 127.255.255.* ]]; then echo clean; else echo unknown; fi
}

port_open() { timeout 6 bash -c 'exec 3<>"/dev/tcp/$1/$2"' _ "$1" "$2" 2>/dev/null; }

# port_user PORT: the program listening on it; fails when the port is free.
port_user() {
	local line
	if have ss; then
		line=$(ss -Hltnp "sport = :$1" 2>/dev/null | head -n 1)
		[ -n "$line" ] || return 1
		sed -n 's/.*users:(("\([^"]*\)".*/\1/p' <<<"$line" | grep . || echo "another program"
	else
		port_open 127.0.0.1 "$1" || return 1
		echo "another program"
	fi
}

# --- the check ----------------------------------------------------------------

check_ip() {
	local zone result answered="" silent="" hits=0 pbl=false
	title "Is this server's address clear?"
	IP4=$(public_ip 4) || IP4=""
	IP6=$(public_ip 6) || IP6=""
	if [ -z "$IP4" ]; then
		bad "No public IPv4 address found. OwnMail needs one to exchange mail with everyone."
		PROBLEMS=$((PROBLEMS + 1))
		return
	fi
	info "Public address: $IP4${IP6:+ and $IP6}"
	for zone in $ZONES; do
		result=$(listed "$IP4" "$zone")
		case "$result" in
		listed*)
			bad "Listed in $zone (${result#listed })"
			hits=$((hits + 1))
			case " ${result#listed } " in *" 127.0.0.10 "* | *" 127.0.0.11 "*) pbl=true ;; esac
			;;
		clean) ok "Not listed in $zone"; answered="$answered $zone" ;;
		*) warn "$zone did not answer this server"; silent="$silent $zone" ;;
		esac
	done
	if $pbl; then
		info "Spamhaus lists it as an address its provider does not mean to send mail from."
		info "Ask your hoster, or remove it yourself: https://check.spamhaus.org/"
	fi
	if [ "$hits" -gt 0 ]; then
		printf '\n  %sThe address is NOT clear.%s Many servers will refuse mail from it.\n' "$R$B" "$N"
		info "Have it removed on the lists' websites, or get another address from your hoster."
		PROBLEMS=$((PROBLEMS + 1))
	elif [ -z "$answered" ]; then
		printf '\n  %sUnclear:%s no list answered this server.\n' "$Y$B" "$N"
		info "Look the address up yourself: https://check.spamhaus.org/"
		PROBLEMS=$((PROBLEMS + 1))
	elif [ -n "$silent" ]; then
		printf '\n  %sThe address is clear%s on the lists that answered.\n' "$G$B" "$N"
		info "Look it up in the others yourself:$silent"
		case "$silent" in *spamhaus*) info "Spamhaus matters most: https://check.spamhaus.org/" ;; esac
	else
		printf '\n  %sThe address is clear.%s\n' "$G$B" "$N"
	fi
}

check_server() {
	local host open=false port user busy=false
	title "Can this server send and receive mail?"
	for host in gmail-smtp-in.l.google.com mx1.mail.icloud.com; do
		if port_open "$host" 25; then open=true; break; fi
	done
	if $open; then
		ok "Outgoing port 25 is open"
	else
		bad "Outgoing port 25 is blocked, so mail to others cannot be delivered directly."
		info "Ask your hoster to open it, or send through a relay (set later in the administration)."
		PROBLEMS=$((PROBLEMS + 1))
	fi
	if [ -n "$IP4" ]; then
		PTR=$(reverse_name "$IP4")
		if [ -n "$PTR" ]; then
			ok "Reverse name of $IP4: $PTR"
		else
			warn "$IP4 has no reverse name (PTR). Set it to the mail server's name at your hoster."
		fi
	fi
	for port in $PORTS; do
		if user=$(port_user "$port"); then
			bad "Port $port is in use by $user"
			busy=true
		fi
	done
	if $busy; then
		info "OwnMail needs these ports. Stop and disable the other programs first."
		info "With a web server on 80 and 443, see $DOCS/Docker.md#behind-your-own-reverse-proxy"
		PORTS_BUSY=true
		PROBLEMS=$((PROBLEMS + 1))
	else
		ok "The ports OwnMail needs are free ($PORTS)"
	fi
	info "Your hoster's firewall cannot be checked from here: these ports must be open there too."
}
PORTS_BUSY=false

# --- the questions ------------------------------------------------------------

valid_hostname() {
	[ "${#1}" -le 253 ] && [[ $1 =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$ ]]
}
valid_email() { [[ $1 =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z0-9-]+$ ]]; }

choose_name() {
	local suggestion="" found other
	title "The mail server's name"
	if [ -z "$MAIL_HOST" ]; then
		$YES && die "--yes needs --hostname."
		info "A name of its own below your domain, e.g. mail.example.com"
		case "$PTR" in mail.* | mx.* | mx[0-9].*) suggestion=$PTR ;; esac
		while :; do
			ask "Name" "$suggestion"
			MAIL_HOST=$(tr '[:upper:]' '[:lower:]' <<<"$REPLY")
			valid_hostname "$MAIL_HOST" && break
			warn "Enter the full name alone, like mail.example.com"
		done
	fi
	while :; do
		found=$(lookup4 "$MAIL_HOST." | paste -sd' ' -)
		if [ "$found" = "$IP4" ] && [ -n "$IP4" ]; then ok "$MAIL_HOST points to $IP4"; break; fi
		warn "$MAIL_HOST points to ${found:-no address}, not to this server."
		info "Enter this record at your DNS provider (at Cloudflare: DNS only, not proxied):"
		info "$MAIL_HOST.  A  ${IP4:-<public IPv4 address>}"
		info "Without it there are no certificates."
		if $YES; then PROBLEMS=$((PROBLEMS + 1)); break; fi
		ask "Check again, continue anyway or quit? (check/continue/quit)" check
		case "$REPLY" in co*) break ;; q*) die "nothing was changed." ;; esac
	done
	other=$(lookup6 "$MAIL_HOST." | paste -sd' ' -)
	if [ -n "$other" ] && [ "$other" != "$IP6" ]; then
		warn "Its AAAA record points to $other, not to this server${IP6:+ ($IP6)}. Correct or remove it."
	elif [ -n "$other" ]; then
		info "It has an AAAA record: see $DOCS/Docker.md#ipv6 for what Docker needs."
	fi
	if [ -n "$IP4" ] && [ "$PTR" != "$MAIL_HOST" ]; then
		warn "The reverse name of $IP4 is ${PTR:-not set}. Set it to $MAIL_HOST at your hoster,"
		info "or big providers will reject or junk your mail. This can be done after installing."
	fi
}

choose_email() {
	[ -z "$EMAIL" ] && ! $YES || return 0
	title "Contact for the certificates"
	info "Optional: an e-mail address for Let's Encrypt, best one on another server."
	while :; do
		ask "E-mail address (empty: none)" ""
		EMAIL=$REPLY
		[ -z "$EMAIL" ] || valid_email "$EMAIL" || { warn "That is not an e-mail address."; continue; }
		return 0
	done
}

# --- installing ---------------------------------------------------------------

# read_release: VERSION, the newest release.
read_release() {
	fetch "https://api.github.com/repos/$REPO/releases/latest" -o "$WORK/release.json" ||
		die "could not read the newest release from GitHub. Try again later."
	parse_release "$WORK/release.json" || die "GitHub named no release."
}

parse_release() {
	VERSION=$(grep -oE '"tag_name": *"v[0-9]+\.[0-9]+\.[0-9]+"' "$1" | head -n 1 | grep -oE '[0-9]+\.[0-9]+\.[0-9]+')
}

release_file() { fetch "https://raw.githubusercontent.com/$REPO/v$VERSION/$1" -o "$2" || die "could not download $1."; }

wait_for() { # SECONDS COMMAND...
	local end=$((SECONDS + $1))
	shift
	until "$@" >/dev/null 2>&1; do
		[ "$SECONDS" -lt "$end" ] || return 1
		sleep 2
	done
}

env_lines() {
	printf 'OWNMAIL_HOSTNAME=%s\n' "$MAIL_HOST"
	[ -z "$EMAIL" ] || printf 'OWNMAIL_ACME_EMAIL=%s\n' "$EMAIL"
}

install_ownmail() {
	if ! have docker; then
		title "Installing Docker"
		fetch https://get.docker.com -o "$WORK/get-docker.sh" || die "could not download Docker's installer."
		sh "$WORK/get-docker.sh" || die "Docker could not be installed. See https://docs.docker.com/engine/install/"
		if have systemctl; then systemctl enable --now docker; fi
	fi
	wait_for 30 docker info || die "Docker is installed but does not run."
	docker compose version >/dev/null 2>&1 ||
		die "Docker's Compose plugin is missing. See https://docs.docker.com/compose/install/linux/"

	title "Installing OwnMail $VERSION"
	mkdir -p "$COMPOSE_DIR"
	release_file docker-compose.yml "$WORK/docker-compose.yml"
	env_lines >"$WORK/env"
	install -m 0600 "$WORK/env" "$COMPOSE_DIR/.env"
	install -m 0644 "$WORK/docker-compose.yml" "$COMPOSE_DIR/docker-compose.yml"
	cd "$COMPOSE_DIR"
	docker compose up -d || die "the containers did not start. After solving it: cd $COMPOSE_DIR && docker compose up -d"
	wait_for 120 docker compose exec -T ownmail wget -q -O /dev/null "$HEALTH_URL" ||
		die "OwnMail does not answer. See: cd $COMPOSE_DIR && docker compose logs ownmail"
}

setup_code() {
	docker compose logs --no-color ownmail 2>&1 |
		sed -n 's/.*setup_code="\{0,1\}\([A-Za-z0-9-]*\).*/\1/p' | tail -n 1
}

finish() {
	local code
	code=$(setup_code) || code=""
	title "OwnMail runs"
	info "1. Open      ${B}https://$MAIL_HOST/admin${N}"
	if [ -n "$code" ]; then
		info "2. Enter     ${B}$code${N}  (creates the first administrator)"
	else
		info "2. Enter the setup code from the log:"
	fi
	info "3. Add your domain and enter the DNS records it shows."
	echo
	info "The certificate can take a minute after the name points here."
	info "Settings and compose file: $COMPOSE_DIR"
	info "Log: cd $COMPOSE_DIR && docker compose logs ownmail"
	info "Updates: Settings → Updates in the administration"
}

already_installed() {
	[ -f /etc/systemd/system/ownmail.service ] || [ -f "$COMPOSE_DIR/docker-compose.yml" ] ||
		{ have docker && [ -n "$(docker ps -aq --filter label=dev.ownmail.updatable 2>/dev/null)" ]; }
}

parse_args() {
	while [ $# -gt 0 ]; do
		case "$1" in
		--check) MODE=check ;;
		--yes) YES=true ;;
		--hostname | --email)
			[ $# -ge 2 ] || die "$1 needs a value."
			if [ "$1" = --hostname ]; then MAIL_HOST=$(tr '[:upper:]' '[:lower:]' <<<"$2"); else EMAIL=$2; fi
			shift
			;;
		--help | -h) usage; exit 0 ;;
		*) usage >&2; die "unknown option $1" ;;
		esac
		shift
	done
	[ -z "$MAIL_HOST" ] || valid_hostname "$MAIL_HOST" || die "--hostname takes a full name like mail.example.com."
	[ -z "$EMAIL" ] || valid_email "$EMAIL" || die "--email is not an e-mail address."
}

main() {
	parse_args "$@"
	[ "$(uname -s)" = Linux ] || die "OwnMail's installer runs on a Linux server."
	local tool
	for tool in curl getent awk timeout; do have "$tool" || die "$tool is missing; install it first."; done
	[ "$MODE" = check ] || [ "$(id -u)" = 0 ] || die "run it as root: sudo bash install.sh"
	WORK=$(mktemp -d)
	trap 'rm -rf "$WORK"' EXIT

	if [ "$MODE" = install ] && already_installed; then
		die "OwnMail is installed here already. To update: Settings → Updates in the administration."
	fi

	printf '%sOwnMail%s: your own mail server\n' "$B" "$N"
	check_ip
	check_server
	if [ "$MODE" = check ]; then
		title "Result"
		[ "$PROBLEMS" = 0 ] || { bad "$PROBLEMS problem(s) to solve before running a mail server here."; exit 1; }
		ok "This server is ready for OwnMail."
		return
	fi
	if $PORTS_BUSY; then die "the ports above must be free first. Nothing was changed."; fi
	if [ "$PROBLEMS" -gt 0 ]; then
		echo
		confirm "There are problems (✗ above). Install anyway?" n || die "nothing was changed. Run the script again once they are solved."
	fi

	PROBLEMS=0
	choose_name
	[ "$PROBLEMS" = 0 ] || die "nothing was changed."
	choose_email
	read_release
	title "Summary"
	info "OwnMail $VERSION in $COMPOSE_DIR"
	if have docker; then info "Docker: installed already"; else info "Docker: gets installed (https://get.docker.com)"; fi
	info "Name: $MAIL_HOST    Contact: ${EMAIL:-none}"
	confirm "Install now?" y || die "nothing was changed."
	install_ownmail
	finish
}

# Run, unless sourced by the test (BASH_SOURCE is empty when piped in).
if [ "${BASH_SOURCE[0]:-$0}" = "$0" ]; then main "$@"; fi
