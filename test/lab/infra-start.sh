#!/bin/bash
# 198.18.0.53 root, .54 com+org, .55 leaf zones
for i in 53 54 55; do ip addr add 198.18.0.$i/24 dev eth0; done
mkdir -p /z && cd /z
mk(){ # zone file-body
 printf '$TTL 60\n@ IN SOA ns.%s admin.%s 1 3600 600 86400 60\n@ IN NS ns.%s\n%b' "$2" "$2" "$2" "$3" > "$1.zone"; }
H=example.com.
mk example.com example.com. 'ns IN A 198.18.0.55\n@ IN A 192.0.2.10\nwww IN A 192.0.2.10\nads IN A 192.0.2.11\ntracker IN A 192.0.2.12\nevil IN A 192.0.2.13\nrebind IN A 192.168.1.1\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' a)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' b)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' c)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' d)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' e)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' f)'"\nbig IN TXT "'$(head -c 200 /dev/zero|tr '\0' g)'"\n*.wild IN A 192.0.2.20\n'
mk iana.org iana.org. 'ns IN A 198.18.0.55\n@ IN A 192.0.2.30\n'
mk dnssec-failed.org dnssec-failed.org. 'ns IN A 198.18.0.55\n@ IN A 192.0.2.40\n'
sign(){ dnssec-keygen -q -a ECDSAP256SHA256 -f KSK "$1" >/dev/null; dnssec-keygen -q -a ECDSAP256SHA256 "$1" >/dev/null; dnssec-signzone -q -S -o "$1" -e +2592000 -N keep -f "$2.signed" "$2.zone" >/dev/null; }
for z in example.com iana.org dnssec-failed.org; do sign $z $z; done
# break the signature chain: publish a DS for a key that is not in the zone
mkdir x; (cd x; dnssec-keygen -q -a ECDSAP256SHA256 -f KSK dnssec-failed.org >/dev/null; dnssec-dsfromkey -2 K*.key > ../dsset-dnssec-failed.org.)
mk com com. 'ns IN A 198.18.0.54\nexample IN NS ns.example\nns.example IN A 198.18.0.55\n'; cat dsset-example.com. >> com.zone; sign com com
mk org org. 'ns IN A 198.18.0.54\niana IN NS ns.iana\nns.iana IN A 198.18.0.55\ndnssec-failed IN NS ns.dnssec-failed\nns.dnssec-failed IN A 198.18.0.55\n'; cat dsset-iana.org. dsset-dnssec-failed.org. >> org.zone; sign org org
printf '$TTL 60\n. IN SOA a.root. admin. 1 3600 600 86400 60\n. IN NS a.root.\na.root. IN A 198.18.0.53\ncom. IN NS ns.com.\nns.com. IN A 198.18.0.54\norg. IN NS ns.org.\nns.org. IN A 198.18.0.54\n' > root.zone; cat dsset-com. dsset-org. >> root.zone; sign . root
dnssec-dsfromkey -2 $(grep -l 'IN DNSKEY 257' K.+*.key) > /www/root.ds
printf '. 3600000 NS a.root.\na.root. 3600000 A 198.18.0.53\n' > /www/root.hints
conf(){ mkdir -p /n$1; { echo "options { directory \"/z\"; listen-on { 198.18.0.$1; }; listen-on-v6 { none; }; recursion no; pid-file \"/n$1/pid\"; session-keyfile \"/n$1/sk\"; dnssec-validation no; allow-query { any; }; };"; echo 'controls { };'; shift; for p in "$@"; do echo "zone \"${p%%=*}\" { type primary; file \"${p#*=}\"; };"; done; } ; }
conf 53 .=root.signed > /n53.conf; conf 54 com=com.signed org=org.signed > /n54.conf; conf 55 example.com=example.com.signed iana.org=iana.org.signed dnssec-failed.org=dnssec-failed.org.signed > /n55.conf
for i in 53 54 55; do named -c /n$i.conf; done
cd /www && exec python3 -m http.server 80
