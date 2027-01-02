# Route selection in COLT 0.0.29

For an existing connection, keep the original private file. Install the new client and open **Test All Methods** while disconnected. A **passed** row means the gateway returned the correct test data on that route. **Skipped** means a dependency was absent or the test was canceled. **Failed** records which checks did not finish correctly. These results alone cannot tell you whether an ISP blocked the connection or a particular website will open.

## What changes with an enhanced profile

| Route choice | On a full original profile | Requirement |
| --- | ---: | --- |
| Original methods | 34 | Existing enrollment |
| Encrypted Client Hello, labeled `ech-` | 26 | Matching ECH configuration from this gateway |
| Local SOCKS5, labeled `socks-` | 20 | Explicit opt-in and a trusted proxy on this device |

This gives up to 80 choices on 34 existing listeners, with 131 separate TCP and UDP payload checks. A smaller enrollment has fewer choices. [BALE Meet](bale.md) is a separate optional method requiring paired grants. An enhanced file does not create a meeting grant. Run `colt-server vpn paths` for the registry, including optional entries.

ECH encrypts the inner TLS ClientHello. It uses the public outer name `public.colt.test` and verifies the enrolled gateway certificate. The peer must accept ECH for that row to pass. The outer name, server address, port and traffic timing can remain observable. This release does not provide domain fronting, SNI impersonation or access to the Psiphon network.

The optional local path uses TCP through SOCKS5 at `127.0.0.1:9050`. Use a proxy you trust. This can be an independently running Tor client where available. COLT neither installs Tor nor checks the proxy's upstream identity. A green SOCKS5 row proves the gateway responded through the configured proxy. A missing companion yields 20 skipped rows on a full profile. An incompatible service on that port can cause failures. On Android, Orbot must run in proxy mode. An opted-in profile excludes the Orbot package from COLT's VPN so that it can establish its own connections. On desktop systems a companion must also be able to connect independently of the VPN. A disconnected test alone cannot establish that.

## Upgrade without replacing an enrollment

| Client | File | Result |
| --- | --- | --- |
| Earlier release | Original file | Keeps its original methods on an upgraded server |
| 0.0.29 | Original file | Keeps its original methods on either server version |
| 0.0.29 | Enhanced file | Adds the enabled options with a matching gateway |
| Earlier release | Enhanced file | May reject the additional fields. Use the original file |

Keep backups of the gateway state and original file. On the upgraded **server**, use the existing enrollment label. The following example matches [the local experiment](methods.md).

~~~sh
umask 077
colt-server vpn enable-ech --state var/multi --client trial > trial-ech.json
~~~

The gateway retains the private ECH key. Only the public configuration and the enrollment certificate fingerprint go in the JSON file. Repeating the command reuses the existing key. Enabling ECH can briefly reconnect the affected listener. Move the public configuration to the trusted **client** and use the original file with the same enrollment.

~~~sh
umask 077
colt-client enhance --profile var/trial.colt --ech trial-ech.json \
  --local-socks --output var/trial-29.colt
colt-client test-all-methods --profile var/trial-29.colt
~~~

Omit `--local-socks` to keep the local proxy disabled. The new file uses the original credentials. Keep it private and use separate enrollments for simultaneous clients. The command refuses to overwrite a file or pair a different enrollment. The server requires no extra listener ports for these options.

## What happens during a failure

The VPN verifies candidates in small groups of up to four per traffic type. It keeps a working route, checks a standby and rotates unsuccessful standbys. It checks TCP and UDP independently. TCP checks reuse a stream and periodically start a fresh one. If both choices fail, the client tries other eligible routes. When none work, that type of traffic goes offline and checks continue. An application may have to reconnect. This is separate from resuming a file transfer.

A working direct route can win even with an active companion. Do not rely on COLT to keep the gateway address private. Route selection has no fixed recovery deadline. Network delay, packet loss and a slow proxy can extend the time to reconnect.

For longer tests use **Generate Diagnostics** for 5 or 10 minutes. Open `summary.txt` first, then compare `methods.json` with `timeline.jsonl`. Gateway statistics combine the alternatives under the corresponding listener. The client distinguishes them. The older simulator format omits the new route labels and marks the projection as truncated. The full report keeps them. See [the report guide](stability.md) for what each file contains.
