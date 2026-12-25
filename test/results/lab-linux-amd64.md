# Lab qualification, Linux AMD64

2026-12-25 15:24 EST, commit 1cc0ea7. Debian 13 containers with systemd on Linux 6.18.44-fc-v5705, Docker 29.10.2.

58 of 68 scenarios passed.

| Area | Scenario | Result | Time | Observed |
|---|---|---|---|---|
| Installation | Fresh Linux AMD64 installation (package, setup, all components) | Passed | 1.1 s | Debian 13 with systemd, four nodes; AdGuard Home, version v1.0.3 |
| Cluster | Three voters and a fourth non-voting replica | Passed | 0.1 s | roles chosen automatically: nonvoter, voter, voter, voter |
| Synchronization | DNS rewrite reaches every node | Passed | 4.8 s | saved through a follower, answered by all four nodes after 4.6 s |
| Synchronization | Filtering rules reach every node | Passed | 5.5 s |  |
| Synchronization | Blocklists and allowlists are downloaded by every node | Passed | 10.7 s |  |
| Synchronization | Client policy reaches every node and is enforced | Passed | 9.3 s |  |
| Synchronization | Every transaction shows what was sent, received and verified | Passed | 0.1 s | 3 API calls recorded with stages proposed > validated > committed > received > applying > verified > acknowledged |
| Synchronization | Direct change waits for review, then is accepted everywhere | Passed | 38.3 s |  |
| Synchronization | Rejected direct change is undone on the node | Passed | 38.0 s |  |
| Synchronization | Conflicting changes are never overwritten silently | Passed | 9.5 s |  |
| Synchronization | Import policy copies a direct change without a loop | Passed | 110.5 s | exactly one revision after two further reconciliation rounds |
| Synchronization | Node override is kept while the cluster value changes | Passed | 12.7 s |  |
| Synchronization | Failed application is reported and working lists stay active | Passed | 11.9 s |  |
| Synchronization | Configuration rollback | Passed | 9.3 s |  |
| Synchronization | Two people editing the same setting: the second is told | Passed | 0.0 s | someone else changed this setting first; reload and review the current value |
| Synchronization | Offline node catches up | Passed | 17.3 s | 3 s after power-on |
| DNS | UDP and TCP resolution, including a truncated answer | Passed | 0.9 s |  |
| DNS | Local recursion from the root, DNSSEC accepted and rejected | Passed | 0.9 s | root, TLD and domain zones signed with ECDSA; a zone with a wrong DS record is refused |
| DNS | Rebinding protection | Passed | 0.1 s |  |
| DNS | Local records of other types | Passed | 9.0 s |  |
| DNS | Invalid resolver settings are refused before they reach a node | Passed | 0.0 s | Recursive resolver: x.lan. TXT "\"a\"'\n  interface: 0.0.0.0" is not a valid record |
| DNS | Cluster manager failure does not affect DNS | Passed | 0.6 s |  |
| Virtual IPs | Two addresses are held by two different nodes | Passed | 14.5 s | 10.77.0.102 on n1, 10.77.0.103 on n2 |
| Virtual IPs | Controlled move to a chosen node | Passed | 9.4 s | moved to n2 in 1.8 s and stayed |
| Virtual IPs | AdGuard Home fails: the address moves | Passed | 12.9 s | n2 to n1, longest gap seen by a client 2.7 s |
| Virtual IPs | AdGuard Home runs but does not answer: treated as unhealthy | Passed | 12.6 s | process frozen on n1, address moved to n2, gap 6.5 s |
| Virtual IPs | Recursive resolver fails: the address moves, other nodes unaffected | Passed | 17.7 s | n2 to n1, gap 1.4 s |
| Virtual IPs | Whole node lost: the address moves | Passed | 8.9 s | n3 to n2, gap 2.6 s |
| Virtual IPs | Failover works while every cluster manager is stopped | Passed | 15.5 s | n1 to n2, gap 2.9 s |
| Virtual IPs | Several consecutive failures | Passed | 14.9 s | n2, n1 and n3 failed in turn; n4 served both addresses |
| Virtual IPs | Planned maintenance moves addresses and DNS keeps answering | Passed | 8.8 s |  |
| Virtual IPs | Duplicate address on the network is reported | Passed | 66.7 s |  |
| Virtual IPs | Address outside the network is refused | Passed | 0.0 s | 172.31.0.5/24 is not on the same network as interface eth0 of n1. Virtual addresses only work within one Layer 2 network |
| Cluster | LAN discovery finds an unconfigured machine, and grants it nothing | Passed | 12.4 s | n5 saw cluster “Lab” and the cluster saw n5 |
| Security | Enrollment is refused with a wrong, used, expired or foreign token | Passed | 0.7 s | wrong secret: the enrollment token is invalid, expired or already used; other cluster: .14:8444: the server is not the cluster named by this enrollment token |
| Security | Setup page is locked without the code from the machine | Passed | 0.0 s |  |
| Cluster | Leader failure: another voter takes over and accepts changes | Passed | 11.7 s | n2 killed, n3 led after 5.1 s; n2 returned as a follower and caught up |
| Cluster | Leadership transfer | Passed | 0.0 s |  |
| Cluster | Network partition: minority stops accepting changes, DNS continues, no second cluster | **Failed** | 0.1 s | RuntimeError: docker exec n1 bash -c "iptables -A INPUT -s 10.77.0.12 -p tcp -j DROP; iptables -A OUTPUT -d 10.77.0.12 -p tcp -j DROP" bash: line 1: iptables: command not found bash: line 1: iptables: command not found  |
| Cluster | Loss of quorum: DNS, filtering, recursion and sign-in continue; changes resume later | Passed | 20.5 s | also after restarting the surviving node |
| Cluster | All nodes lose power at once | Passed | 6.6 s | cluster complete again after 6 s |
| Cluster | Fifth node joins; five voters are chosen | Passed | 25.2 s |  |
| Cluster | Snapshot and restore of consensus state | Passed | 13.2 s | replayed from the consensus log without the saved copy |
| Security | Certificate rotation without interruption | Passed | 6.3 s |  |
| Security | Removed node cannot authenticate again, even with its old certificate | Passed | 0.9 s | alert bad certificate |
| Security | Certificate from another authority is rejected | Passed | 0.5 s | also without any certificate |
| Security | Roles, API tokens and sessions | Passed | 3.8 s | accounts created on n1 worked on n2 and n3; revocation was immediate on every node |
| Security | CSRF, anonymous access and login throttling | **Failed** | 0.2 s | URLError: <urlopen error [Errno 111] Connection refused> |
| Security | Input that tries to run commands is refused | **Failed** | 0.6 s | AssertionError: expected HTTP 422, but the request was accepted |
| Security | No secrets in logs, transactions, diagnostics or plain backups | **Failed** | 1.7 s | E: 422 sql: Scan error on column index 0, name "idx": converting driver.Value type int64 ("-1") to a uint64: invalid syntax |
| Security | Encrypted backup: needs its passphrase, restores configuration | Passed | 12.7 s | a damaged archive was detected: the backup is damaged: archive/tar: invalid tar header |
| Telemetry | Queries of all nodes in one search, with filters and export | Passed | 6.0 s | health checks are excluded; the blocked malware domain raised a security event |
| Telemetry | Live stream carries queries from other nodes | Passed | 9.6 s | 6.5 s after the query on n3 |
| Telemetry | Offline node is shown as missing, not as zero | Passed | 14.3 s |  |
| Telemetry | DNS tunnel and DNS bypass are detected | Passed | 6.1 s | both raised |
| Telemetry | Notifications: delivered once, repeats held back | **Failed** | 0.1 s | RuntimeError: docker exec n1 bash -c "mkdir -p /lab; cat > /lab/hook.py <<X\nimport http.server,json\nclass H(http.server.BaseHTTPRequestHandler):\n  def do_POST(s):\n    b=s.rfile.read(int(s.headers[\"Content-Length\"])); open(\"/lab/hook.log\",\"a\").write(json.dumps({\"path\":s.path,\"key\":s.hea |
| Installation | Port conflict: clear message and complete rollback | Passed | 14.3 s | Error: port 53 is used by python3; stop it and try again |
| Installation | Interrupted installation can be repeated | Passed | 21.0 s |  |
| Cluster | Single-node cluster | Passed | 0.1 s |  |
| Installation | Upgrade keeps identity and configuration | Passed | 1.9 s |  |
| Installation | Uninstall keeps DNS; purge removes data | Passed | 6.3 s |  |
| Installation | Adopting an existing AdGuard Home preserves everything | **Failed** | 17.3 s | RuntimeError: docker exec n6 bash -c "cat /opt/AdGuardHome/AdGuardHome.yaml" cat: /opt/AdGuardHome/AdGuardHome.yaml: No such file or directory  |
| Installation | Existing AdGuard Home joins only after differences are accepted | **Failed** | 17.4 s | RuntimeError: docker exec n6 bash -c "cat /opt/AdGuardHome/AdGuardHome.yaml" cat: /opt/AdGuardHome/AdGuardHome.yaml: No such file or directory  |
| Installation | Nonstandard AdGuard Home directory | **Failed** | 12.6 s | AssertionError: {'present': False, 'binary': '', 'workDir': '', 'configPath': '', 'service': '', 'running': False, 'container': False, 'url': '', 'dnsBind': None, 'dnsPort': 0, 'users': None, 'version': '', 'notes': None} |
| Updates | Rolling update of this application, one node at a time | **Failed** | 54.4 s | AssertionError:  |
| Updates | Tampered update is refused and the plan stops | **Failed** | 26.7 s | AssertionError:  |
| Updates | New version that does not start is rolled back | Passed | 391.9 s | n3 returned to 1.0.1 by itself; the other three nodes were not touched |
| Recovery | Permanent loss of the majority: rebuild from one node, others must rejoin | Passed | 19.3 s | Recovered cluster "Lab" at revision 35 (generation 2). Start the service again. |
