# Android VPN diagnostics verification

## Scope and build

COLT Android 0.0.25, version code 25, release APK for arm64-v8a and x86_64. The certificate SHA-256 digest matched the signed 0.0.23 APK. Android signature schemes v2 and v3 and 16 KiB alignment passed. The APK SHA-256 is `c1529d4d1ca3b772e1693b7c596229b40dc5f0b96f3c2f55a85688dea2f3d347`. The app requests the same Android platform permissions as 0.0.23. AndroidX also declares an app-specific signature permission for receiver isolation.

The test used a disposable Android 15 ARM64 emulator, an isolated Docker gateway published only on host loopback, and a throwaway three-method version 2 profile. The gateway permitted one synthetic destination with a DNS responder and a 1,024-byte HTTP response. A separate local fixture app issued requests only while Android reported a VPN. No tester profile, external lookup, production endpoint, AWS service or physical phone was used.

The user-flow test installed the signed build over 0.0.24, selected a profile through Android's document picker, approved the system VPN prompt and used visible buttons. A local receiving app opened the ZIP from the Android chooser with the temporary read grant. The offline test used Android's Save dialog. All archives inspected were obtained through these actions. No app-private files were read to substitute for export.

## Automated checks

| Suite | Outcome |
| --- | --- |
| Linux Go suite with gVisor and QUIC in a network-disabled container | Passed. Includes health error categories, retry/fallback events, window jitter, bounded observer queues, fixed DNS header matching, expiry, split header handling and fast-path accounting. |
| Android debug JVM tests | 8 passed. Includes 900 writes under a reduced byte budget, oldest-record removal, simulated expiry, torn writes, reopen after restart, unsafe fields, ZIP consistency, stall and recovery, UDP failure, stale service exits and the existing network report. |
| Release build and lint | Successful. 0 errors and 49 warnings. The warnings include untranslated UI strings and deprecated APIs. |
| Simulator Python suite | 66 passed. Live ZIP cases cover field and type validation, unsupported archives, missing or conflicting attribution, retention, deduplication and exclusion from calibration. |

To repeat the automated suites from their respective checkouts with the Android toolchain and local dependencies installed, use the commands below.

```sh
# COLT
go test -count=1 -tags with_gvisor,with_quic ./...
./scripts/build-android.sh --release
(cd client/android && ./gradlew --no-daemon :app:testDebugUnitTest :app:assembleRelease :app:lintRelease)
python3 tests/verify-live-report.py /path/to/lab-export.zip
# Only for a deliberately stalled disposable fixture
python3 tests/verify-live-report.py /path/to/stalled.zip --stall --profile /path/to/lab-fixture.colt

# Simulator
QT_QPA_PLATFORM=offscreen python3 -m unittest discover -s tests -p 'test_*.py'
```

The archive checker tests the event projection and every category against the timeline and searches for accidental disclosure without printing the input. It is an additional check, not a proof of anonymity.

## Fault experiments

| Experiment | Observation |
| --- | --- |
| Connected and disconnected export | Both the home-screen and Device VPN buttons opened Android's chooser. The receiving app read all 13 files. A disconnected export required no profile or internet. |
| Initial connection | TCP and UDP used WireGuard. The fixture received successful DNS answers and HTTP 200 responses. |
| DNS-specific failure | The fixture returned SERVFAIL for DNS and still answered HTTP. The report separated DNS errors from successful gateway replies. |
| Silent service behind a reachable gateway | The fixture withheld both HTTP and DNS responses. COLT displayed a possible traffic stall. One export made during this failure contained 380 successful gateway checks, zero failed checks, four DNS answers and 14 DNS errors. Its service was running and the classifier flagged a possible stall. |
| Delayed and dropped packets | The local gateway used a 240 ms egress delay followed by 32% configured random loss. The traffic-control counters showed 127 drops in one run. The report recorded elevated check times and failures. The importer does not turn failed checks into a packet-loss percentage. |
| Method failures | With two fixture listeners blocked, the UI selected Shadowsocks for both protocols. A separate run during transition had three successful DNS responses but three failed HTTP connections. A repeat with the same fixture later had HTTP 200 responses, illustrating why successful selection alone cannot establish internet access. |
| Complete gateway loss | With 100% egress loss, the UI showed both methods offline. The route monitor kept retrying and resumed selection after the fault was removed. |

## Android and simulator checks

* Wi-Fi was disabled with mobile data enabled, then mobile data was disabled too. The recordings contain Wi-Fi, cellular, offline, then restored Wi-Fi. The offline report correctly classified no underlying link even though Android had marked the VPN validated. An HTTP 200 response and DNS reply followed restoration.
* Android's Data Saver and background app restriction were enabled, the display was put to sleep and the disposable emulator was forced into deep idle. The ZIP captured restricted background, data saver on, noninteractive and Doze simultaneously. Those observations cannot establish that the OS caused a specific interruption.
* After a force-stop and relaunch, home-screen export retained 565 events including the three process exit records. The last state was `process_exited`. This was a process termination exercise, not a physical reboot, genuine memory-pressure kill or native crash.
* A diagnostic ZIP captured after the gateway faults contained 866 checks, 70 failures, 13 successful DNS answers and 14 DNS errors. Its timeline included WireGuard, OpenVPN over TCP, Shadowsocks and offline selections. The report showed fallback, retries, traffic resumption, separate UDP failure and high latency. No dropped observations were reported in this recording.
* The isolated simulator image imported a ZIP directly from the chooser and queued no calibration. Review tests verified the original single-file format as well as the new archive. The private UI showed health, DNS and failure filters, pagination and narrow and wide layouts.
* Archive checks examined all entries, including the simulator projection. They checked the fixture credentials and label, addresses, local machine/user strings, fictional DNS name and common identifier patterns. The APK and changed source were also scanned for local identifiers and fixture secrets. These checks cover known patterns only.
* The Android fault sequence was run during development and repeated after the counter and recovery fixes. A final text-only revision made the internet-state sentence in the English summary clearer. The release was rebuilt, re-signed and reinstalled on the same emulator. Its subsequent exports retain earlier events across that update.

## Additional regressions and limits

The focused diagnostics suite passed under the Go race detector. Running the entire multipath suite with the race detector timed out in the existing two-second protocol round trips. The three-protocol subset reproduced those TCP deadlines on the unchanged COLT revision `c5665e3`. There was no race-detector data-race finding. The normal Go suite passed. The separate Linux TUN test initially hit one EOF on Trojan HTTPUpgrade UDP with IPv6 disabled. Two complete reruns passed in both IP configurations. The intermittent EOF remains unexplained.

Live tests used the three local methods listed above. No production service, carrier, physical phone, OEM battery manager, old Android release, real participant file or independent public internet endpoint was tested. The Android emulator is not evidence about behavior in any country. The legacy backend, OS permission revocation and individual vendor memory policies were not exercised end to end. Packet drops came from a controlled local shaper. The app does not infer a public path, diagnose a filtering provider or claim to know a site's availability from a gateway reply. No long-term power benchmark or real 30-minute saturation run was performed. Retention and overflow used synthetic timestamps and a smaller byte cap.

## خلاصهٔ آزمون و محدودیت‌ها

آزمایش در شبیه‌ساز محلی اندروید ۱۵، با پروفایل ساختگی و سرور محلی انجام شد. دکمهٔ خروجی در زمان اتصال و قطع بودن، منوی اشتراک‌گذاری و ذخیرهٔ آفلاین آزمایش شدند. هر ۱۳ فایل باز شدند. در نمونهٔ وقفه، هر ۳۸۰ بررسی دروازه موفق بود ولی ۱۴ خطای DNS ثبت شد. گزارش احتمال توقف ترافیک را نشان داد. پس از بازگشت پاسخ‌ها، بازیابی ترافیک در گزارش بعدی دیده شد. تغییر وای‌فای به شبکهٔ همراه، قطع کامل، بازگشت اتصال، محدودیت پس‌زمینه، خاموشی صفحه، Doze و باقی ماندن رویدادها پس از توقف اجباری نیز بررسی شدند.

هشت آزمون اندروید و ۶۶ آزمون شبیه‌ساز موفق بودند. آزمون عادی Go و آزمون تشخیص رقابت داده برای بخش گزارش‌گیری موفق بودند. در اجرای گسترده با ابزار تشخیص رقابت، مهلت چند آزمون ارتباطی تمام شد. همین مشکل در نسخهٔ قبلی نیز تکرار شد. در آزمون جداگانهٔ لینوکس یک بار ارتباط UDP زود بسته شد و دو اجرای کامل بعدی موفق بودند. این مورد هنوز علت قطعی ندارد.

گوشی واقعی، اپراتور واقعی، اینترنت عمومی، شرایط داخل ایران، همهٔ نسخه‌های اندروید و رفتار باتری سازندگان مختلف آزمایش نشدند. بررسی سقف حافظه و انقضا با زمان ساختگی و سقف کوچک‌تر انجام شد. گزارش‌ها شامل زمان و اطلاعات شبکه هستند و باید محرمانه بمانند.

## Delivered example and final APK

The example `COLT-Diagnostics-20261230-202749.zip` was produced with the final APK's **Export VPN Diagnostics** button during a second simulated stall. The chooser delivered the original ZIP unchanged to the local receiver. Its SHA-256 is `ce7750a641c7a4e50f33ba01ce8d3a5a9ecf156ba1ea4cda3af00b46ced20f95`.

The ZIP covers multiple experiments including the previous session retained across an update. Of 1,759 gateway checks in the retained window, 1,620 passed and 139 failed, including candidates. There are 18 observed DNS answers and 26 errors. At export, TCP used OpenVPN over TCP and UDP used Shadowsocks. The gateway had recently replied. Android marked the VPN validated. Incoming data had stopped and the report classified a possible stall. The file contains 718 timeline entries, no reported drops and no truncation. These figures are lab observations only.

The final build also exported during initial gateway checks before a method was selected, just after fault removal and route recovery, after application traffic returned, and after an explicit disconnect. The first export had no active-method evidence yet. A follow-up recorded the recovery, and the final one showed the service stopped. Export while switching was exercised around fault recovery, without synchronizing a button press to the exact internal selector update. The offline and stalled files were uploaded to a throwaway loopback instance of the simulator's private review HTTP handler through its dashboard form. Both imports returned 201, the timeline and filtering controls worked at 390 and 1,220 pixels, and the jobs table remained empty. Ten UI-generated files passed the standalone consistency and privacy checks. No report was sent to an external service.

نمونهٔ تحویلی با دکمهٔ برنامه و در زمان وقفهٔ دوم ساخته شد. در این لحظه، پاسخ دروازه دریافت می‌شد ولی بازگشت داده متوقف شده بود. این فایل ۷۱۸ رویداد از چند آزمایش دارد. از ۱۷۵۹ بررسی مسیر فعال و جایگزین، ۱۳۹ مورد ناموفق بودند. ۱۸ پاسخ DNS و ۲۶ خطا ثبت شد. در خروجی بعدی بازگشت داده ثبت شد. هیچ‌یک از دو گزارش واردشده در داشبورد محلی کاری برای تغییر تنظیمات شبیه‌ساز ایجاد نکرد.
