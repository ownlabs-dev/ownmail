#!/usr/bin/env bash
# Tests the decisions of deploy/install.sh with made-up DNS and network
# answers; installs nothing. Run: deploy/install_test.sh
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=deploy/install.sh
. ./install.sh
set +e

fail=0
is() { [ "$2" = "$3" ] || { echo "FAIL $1: got '$2', want '$3'"; fail=1; }; }
yes_() { "${@:2}" || { echo "FAIL $1"; fail=1; }; }
no_() { ! "${@:2}" || { echo "FAIL $1"; fail=1; }; }

# --- made-up answers: DNS holds "name address" lines ---
DNS=""
lookup4() { awk -v n="$1" '$1 == n {print $2}' <<<"$DNS"; }
public_ip() { [ "$1" = 4 ] && echo 192.0.2.7; }
canaries="2.0.0.127.zen.spamhaus.org. 127.0.0.2
2.0.0.127.bl.spamcop.net. 127.0.0.2
2.0.0.127.psbl.surriel.com. 127.0.0.2
2.0.0.127.bl.mailspike.net. 127.0.0.2"
verdict() { PROBLEMS=0; check_ip >"$tmp"; echo "$PROBLEMS $(grep -oE 'NOT clear|is clear\.|is clear on|is clear|Unclear' "$tmp" | head -n 1)"; }
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

DNS=$canaries
is "clean" "$(listed 192.0.2.7 zen.spamhaus.org)" clean
is "all clean" "$(verdict)" "0 is clear."
DNS="$canaries
7.2.0.192.zen.spamhaus.org. 127.0.0.11"
is "listed" "$(listed 192.0.2.7 zen.spamhaus.org)" "listed 127.0.0.11"
is "listed verdict" "$(verdict)" "1 NOT clear"
yes_ "says how to leave the policy list" grep -q "does not mean to send" "$tmp"
# Spamhaus turns the resolver away, for the address and the test entry.
DNS="$(grep -v spamhaus <<<"$canaries")
7.2.0.192.zen.spamhaus.org. 127.255.255.254
2.0.0.127.zen.spamhaus.org. 127.255.255.254"
is "refused" "$(listed 192.0.2.7 zen.spamhaus.org)" unknown
is "refused verdict" "$(verdict)" "0 is clear on"
yes_ "points to Spamhaus" grep -q "check.spamhaus.org" "$tmp"
DNS=""
is "no answer" "$(listed 192.0.2.7 bl.spamcop.net)" unknown
is "no answer verdict" "$(verdict)" "1 Unclear"

for h in mail.example.com a.b-c.example.co mail.xn--mnchen-3ya.de mail.example.xn--p1ai; do yes_ "name $h" valid_hostname "$h"; done
# shellcheck disable=SC2016
for h in localhost https://mail.example.com mail.example.com/ 'mail.example.com {' '$(id).example.com' -a.example.com mail..com 192.0.2.7 $'mail.example.com\nX=1'; do no_ "name $h" valid_hostname "$h"; done
yes_ "email" valid_email you+x@example.com
for e in you 'you@example.com }' $'you@example.com\nX=1' '"a"@b.c'; do no_ "email $e" valid_email "$e"; done
yes_ "ip" valid_ip4 192.0.2.7
for i in 256.1.1.1 1.2.3 '<html>' ""; do no_ "ip $i" valid_ip4 "$i"; done

# GitHub answers with and without line breaks.
printf '{\n  "tag_name": "v1.4.0",\n  "body": "x"\n}\n' >"$tmp"
yes_ "release" parse_release "$tmp"
is "release version" "$VERSION" 1.4.0
printf '{"tag_name":"v1.10.2","body":"x"}' >"$tmp"
yes_ "release on one line" parse_release "$tmp"
is "release version on one line" "$VERSION" 1.10.2
printf '{"message":"API rate limit exceeded"}' >"$tmp"
no_ "no release" parse_release "$tmp"

MAIL_HOST=mail.example.com EMAIL=""
is "settings" "$(env_lines)" "OWNMAIL_HOSTNAME=mail.example.com"
EMAIL=you@example.com
is "settings with contact" "$(env_lines | tail -n 1)" "OWNMAIL_ACME_EMAIL=you@example.com"
is "lists as in OwnMail" "$ZONES" \
	"zen.spamhaus.org $(sed -n 's/^var SenderBlocklists = \[\]string{\(.*\)}$/\1/p' ../internal/mail/config/api.go | tr -d '",')"

[ "$fail" = 0 ] && echo "ok"
exit "$fail"
