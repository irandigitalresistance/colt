# COLT

[English README](README.md)

برنامهٔ COLT دو نوع پروفایل دارد. **پروفایل VPN** ترافیک دستگاه‌های اندروید، مک و ویندوز را از طریق دروازهٔ WireGuard روی سرور لینوکسی عبور می‌دهد. با **پروفایل انتقال داده** می‌توانید در اندروید و خط فرمان لینوکس، ارسال و دریافت فایل را آزمایش کنید. ابزار خط فرمان لینوکس پروفایل VPN را هم آزمایش می‌کند. COLT مستقل از شبیه‌ساز سانسور اینترنت ایران کار می‌کند و استفاده از شبیه‌ساز اختیاری است.

در آزمایش انتقال داده، سرور دو مسیر HTTPS روی دو درگاه جدا دارد. اگر یکی از مسیرها قطع شود، کلاینت می‌تواند از مسیر دیگر و از آخرین بخش تأییدشده ادامه دهد، حتی پس از راه‌اندازی دوباره. هر کلاینت فایل `.colt` و پوشهٔ وضعیت خودش را دارد. سرور فایل‌های آزمایشی را می‌سازد و داده‌های دریافتی را بررسی می‌کند.

| مسیر پیش‌فرض | درگاه | پروتکل |
| --- | --- | --- |
| `https-h1` | `18443` | HTTP/1.1 روی TLS |
| `https-h2` | `18444` | HTTP/2 روی TLS |

## برنامه‌ها

| پوشه | برنامه |
| --- | --- |
| [`server/cli/`](server/cli/) | خط فرمان سرور لینوکس، دروازهٔ WireGuard، صدور پروفایل و آمار زنده |
| [`client/cli/`](client/cli/) | خط فرمان کلاینت لینوکس برای بررسی مسیرها، انتقال فایل و تهیهٔ گزارش |
| [`client/android/`](client/android/) | کلاینت اندروید برای بررسی مسیرها، انتقال فایل و VPN کل دستگاه |
| [`client/windows/`](client/windows/) | کلاینت VPN ویندوز |
| [`client/macos/`](client/macos/) | کلاینت VPN مک |

## آزمایش همهٔ روش‌ها

فایل `.colt` مخصوص VPN را وارد کنید. در مک و ویندوز، یا در بخش **Device VPN** اندروید، گزینهٔ **Test All Methods** را بزنید. ابتدا اتصال COLT را قطع کنید تا دو اتصال هم‌زمان با یک کلید برقرار نشود. آزمایش از یک تونل موقت در حافظه استفاده می‌کند و مسیر ترافیک دستگاه را تغییر نمی‌دهد.

- **WireGuard / UDP** بررسی می‌کند که دروازهٔ مشخص‌شده در فایل، به درخواست تازهٔ اتصال پاسخ معتبر می‌دهد یا نه. اگر به‌جای نشانی IP نام میزبان ثبت شده باشد، برنامه ابتدا آن نام را به نشانی IP تبدیل می‌کند.
- **DNS / UDP** و **DNS / TCP** از داخل تونل، نشانی IPv4 دامنهٔ `example.com` را از هر سرور DNS در فایل می‌پرسند.
- **DNS over HTTPS** برای نشانی‌های شناخته‌شدهٔ Cloudflare، Google و Quad9، پروتکل‌های HTTP/1.1 و HTTP/2 را جداگانه بررسی می‌کند. برنامه گواهی، نسخهٔ HTTP و پاسخ DNS را بررسی می‌کند. برای سایر سرورهای DNS، این دو آزمایش با وضعیت «اجرا نشده» نمایش داده می‌شوند.

برای هر آزمایش، نتیجه و زمان پاسخ نمایش داده می‌شود. اگر دروازه پاسخ ندهد، ممکن است نشانی یا کلیدها اشتباه باشند، سرور در دسترس نباشد یا شبکه عبور UDP را محدود کرده باشد. اگر اتصال اولیه برقرار شد ولی بررسی DNS شکست خورد، نشانی‌های داخل تونل، هدایت ترافیک در سرور و سرویس DNS را بررسی کنید. آزمایش‌های DNS از داخل همان تونل WireGuard انجام می‌شوند. فهرست پژوهشی شامل ابزارهای دیگری هم هست که در این نسخه کلاینت اجرایی ندارند.

برای فایل **انتقال داده** در اندروید، گزینهٔ **Test All Methods** را در بخش **Transfer server** بزنید. برنامه همهٔ مسیرهای HTTPS و سرویس اختیاری DNS آزمایشگاه را بررسی می‌کند و پس از شکست یک مسیر، آزمایش را ادامه می‌دهد.

ابزار خط فرمان هر دو نوع فایل را می‌پذیرد. گزارش را به صورت JSON نمایش می‌دهد یا با گزینهٔ `--output` در فایل ذخیره می‌کند. اگر آزمایشی شکست بخورد، کد خروج غیرصفر خواهد بود. برای عیب‌یابی، گزارش را به‌صورت خصوصی بفرستید و کلید داخل فایل را فقط در اختیار کاربر همان پروفایل قرار دهید.

~~~sh
colt-client test-all-methods --profile device.colt --output results.json
~~~

## ساخت برنامه‌ها در لینوکس

به Go نسخهٔ ۱٫۲۶ یا بالاتر نیاز دارید. در اولین ساخت کلاینت، وابستگی‌های WireGuard و شبکه با نسخه‌های مشخص‌شده در `go.mod` دریافت می‌شوند.

~~~sh
git clone git@github.com:irandigitalresistance/colt.git
cd colt
mkdir -p build
go test ./...
go build -trimpath -buildvcs=false -o build/colt-server ./server/cli
go build -trimpath -buildvcs=false -o build/colt-client ./client/cli
~~~

اگر Docker دارید، با اجرای `./scripts/build.sh` هر دو برنامه برای لینوکس روی amd64 و arm64 و برای معماری دستگاه فعلی ساخته می‌شوند. فایل‌های اجرایی لینوکس در `build/linux/` قرار می‌گیرند. پس از ساخت، با دستور `python3 scripts/package.py` دو بستهٔ فشرده و فایل بررسی SHA-256 آن‌ها در `build/packages/` نوشته می‌شوند.

## اجرا روی یک دستگاه

در ترمینال اول سرور را آماده و یک پروفایل بسازید. سرور به‌طور پیش‌فرض روی نشانی `127.0.0.1` گوش می‌دهد. سرور یک گواهی TLS محلی می‌سازد و گواهی اعتماد و اطلاعات احراز هویت کلاینت را در پروفایل می‌گذارد.

~~~sh
./build/colt-server init --state var/server
./build/colt-server profiles --state var/server --out var/profiles
./build/colt-server serve --state var/server
~~~

در ترمینال دوم، از همان پوشهٔ پروژه هر دو مسیر را بررسی کنید و یک دریافت فایل انجام دهید.

~~~sh
./build/colt-client check --profile var/profiles/client-1.colt \
  --state var/client-1 --experiment first-run

./build/colt-client run --profile var/profiles/client-1.colt \
  --state var/client-1 --experiment first-run --id download-1 \
  --direction download --bytes 8388608 --pace 150ms
~~~

حجم فایل دریافتی ۸ مِبی‌بایت است. مکث میان بخش‌های فایل به شما فرصت می‌دهد که انتقال را با **Ctrl+C** متوقف کنید. برای ادامه، همان دستور را با همان پروفایل، پوشهٔ وضعیت، نام آزمایش، شناسهٔ انتقال، جهت و اندازهٔ فایل دوباره اجرا کنید. برای آزمایش ارسال، یک شناسهٔ تازه و گزینهٔ `--direction upload` را به کار ببرید. فایل‌ها به‌صورت خودکار و حداکثر با حجم ۱۲۸ مِبی‌بایت تولید می‌شوند.

پس از پایان انتقال، کلاینت تعداد بایت‌های تأییدشده، چکیدهٔ SHA-256 و تعداد تلاش‌ها را نمایش می‌دهد. برنامهٔ دریافت‌کننده فایل و وضعیت انتقال را در پوشهٔ خودش نگه می‌دارد. اگر حل‌کنندهٔ DNS آزمایشی تنظیم نشده باشد، بررسی اختیاری DNS با وضعیت `unsupported` نمایش داده می‌شود. کارکرد مسیرهای HTTPS به این بررسی وابسته نیست.

## اجرا روی دو دستگاه در یک شبکهٔ خصوصی

هنگام آماده‌سازی سرور، نشانی IPv4 خصوصی همان دستگاه را با گزینهٔ `--address` تعیین کنید. کلاینت باید به هر دو درگاه تنظیم‌شده روی آن نشانی دسترسی داشته باشد. اگر درگاه‌ها را با `--h1-port` یا `--h2-port` تغییر دادید، تنظیم‌های تازه از طریق پروفایل تولیدشده به کلاینت می‌رسند.

برای ساخت چند پروفایل با نام‌های جدا می‌توانید از یک دستور استفاده کنید.

~~~sh
./build/colt-server profiles --state var/server --out var/profiles \
  --clients laptop,desktop
~~~

فقط فایل `.colt` مربوط به همان کلاینت را از مسیری مطمئن به دستگاهش منتقل کنید و مجوز فایل را روی `0600` بگذارید. وضعیت سرور، پروفایل‌های صادرشده و پوشه‌های وضعیت کلاینت‌ها را خصوصی نگه دارید. برای افزودن کلاینت تازه لازم نیست سرور را متوقف کنید. برای هر کلاینت از پوشهٔ وضعیت جداگانه استفاده کنید.

## ساخت و اتصال برنامهٔ اندروید

برای ساخت برنامه روی لینوکس یا macOS به Go نسخهٔ ۱٫۲۶ یا بالاتر، JDK نسخهٔ ۱۷ یا بالاتر و Android SDK نیاز دارید. در SDK Manager اندروید استودیو، پلتفرم Android API 36، ابزارهای Platform-Tools و NDK نسخهٔ 28.2.13676358 را نصب کنید. اگر SDK در مسیری جز مسیر پیش‌فرض نصب شده است، `ANDROID_HOME` را تنظیم کنید.

~~~sh
./scripts/build-android.sh
adb install -r client/android/app/build/outputs/apk/debug/app-debug.apk
~~~

نسخهٔ آزمایشی روی اندروید ۸٫۰ یا جدیدتر با پردازندهٔ ۶۴ بیتی ARM یا x86 اجرا می‌شود. برای گوشی یک پروفایل `.colt` جدا بسازید و آن را به همان شبکهٔ خصوصی سرور وصل کنید. در برنامه ابتدا **Import profile** و سپس **Test All Methods** را بزنید. اندازهٔ فایل و جهت **Download** یا **Upload** را انتخاب کنید و **Start transfer** را بزنید. با **Pause** می‌توانید انتقال را متوقف کنید و با **Resume transfer** از آخرین بخش تأییدشده ادامه دهید. اگر برنامه حین انتقال ناخواسته بسته شود، پس از باز کردن دوباره، انتقال خودکار ادامه پیدا می‌کند. فایل‌های آزمایشی در فضای خصوصی برنامه ساخته و بررسی می‌شوند. این بخش برای انتقال فایل‌های آزمایشی است. برای تنظیم مسیریابی کل دستگاه، **Open device VPN** را بزنید.

اگر گوشی با USB وصل است و USB debugging فعال است، می‌توانید سرور و پروفایل را برای نشانی محلی بسازید و درگاه‌ها را از طریق USB در اختیار برنامه قرار دهید.

~~~sh
adb reverse tcp:18443 tcp:18443
adb reverse tcp:18444 tcp:18444
~~~

پس از آزمایش، این مسیرها را با `adb reverse --remove tcp:18443` و `adb reverse --remove tcp:18444` پاک کنید. برای اتصال از راه شبکهٔ خصوصی نیازی به این مسیرهای USB نیست.

## عبور ترافیک اندروید از COLT

در بخش **Device VPN**، پروفایل COLT با پسوند `.colt` وارد می‌کنید. ترافیک برنامه‌های اندروید از طریق WireGuard روی UDP به دروازهٔ COLT می‌رسد. گوشی باید به نشانی دروازه دسترسی داشته باشد. دروازه به‌طور پیش‌فرض ترافیک IPv4 را عبور می‌دهد. برای عبور IPv6، آن را روی سروری که اتصال IPv6 دارد فعال کنید. [مسیریابی VPN در اندروید](https://developer.android.com/develop/connectivity/vpn) · [WireGuard](https://www.wireguard.com/quickstart/)

برای راه‌اندازی دروازهٔ لینوکس با Docker، نشانی نمونه را با نشانی شبکهٔ محلی کامپیوتر جایگزین کنید. اگر گوشی در همان شبکه است، همین نشانی را در پروفایل اعلام کنید.

~~~sh
export COLT_VPN_BIND_IP=192.168.1.20
export COLT_VPN_PORT=51820
docker compose -f compose.vpn.yaml build gateway
docker compose -f compose.vpn.yaml run --rm --no-deps gateway vpn init \
  --state /state --endpoint "$COLT_VPN_BIND_IP:$COLT_VPN_PORT"
docker compose -f compose.vpn.yaml run --rm --no-deps gateway vpn enroll \
  --state /state --client phone --output /state/phone.colt
docker compose -f compose.vpn.yaml up -d gateway
docker compose -f compose.vpn.yaml cp gateway:/state/phone.colt ./phone.colt
chmod 600 phone.colt
docker compose -f compose.vpn.yaml exec -T gateway rm /state/phone.colt
~~~

پروفایل را از راهی امن به گوشی منتقل کنید. در برنامه، بخش **Device VPN** را باز کنید و **Import VPN profile** و سپس **Connect VPN** را بزنید. درخواست اتصال اندروید را تأیید کنید. COLT زمان برقراری اتصال با دروازه را نشان می‌دهد. می‌توانید از صفحهٔ COLT خارج شوید و همچنان از VPN استفاده کنید. برای پایان اتصال **Disconnect VPN** را بزنید.

~~~sh
docker compose -f compose.vpn.yaml exec -T gateway \
  colt-server stats --vpn --state /state --watch
~~~

سرور، پروتکل VPN، زمان آخرین دست‌دهی و حجم دادهٔ هر کلاینت و مجموع ترافیک TCP و UDP را نمایش می‌دهد. ردیف‌های TCP/443 و UDP/443 ترافیک را بر اساس پروتکل انتقال و درگاه می‌شمارند. با `--json` می‌توانید هر به‌روزرسانی را در قالب JSON ببینید. برای لغو یک پروفایل، دستور `colt-server vpn revoke --state /state --client phone` را داخل کانتینر دروازه اجرا کنید.

برای اجرای مستقیم در لینوکس، ابزارهای `wireguard-tools`، `iproute2` و `nftables` را نصب کنید، ارسال بسته‌ها را در فضای شبکهٔ دروازه فعال کنید و از همان دستورهای `vpn init`، `vpn enroll` و `vpn serve` استفاده کنید. در گزینهٔ `--egress` رابط خروجی اینترنت سرور را مشخص کنید. اگر سرور به اینترنت IPv6 دسترسی دارد و ارسال بسته‌های IPv6 روی آن فعال است، هنگام راه‌اندازی گزینهٔ `--ipv6-egress` را اضافه کنید. هنگام اتصال، گوشی ترافیک هر دو خانوادهٔ نشانی را وارد VPN می‌کند.

### نصب کلاینت ویندوز و macOS

کلاینت‌های ویندوز و مک همان پروفایل `.colt` را می‌پذیرند که بخش **Device VPN** در اندروید می‌خواند. می‌توانید یک پروفایل را بین دستگاه‌ها جابه‌جا کنید. برای اتصال هم‌زمان چند دستگاه، برای هر کدام پروفایل `.colt` جدا بسازید.

- **ویندوز ۱۰ یا ۱۱.** WireGuard for Windows را نصب کنید و نسخهٔ x64 یا ARM64 برنامهٔ COLT را اجرا کنید. در **Import profile…** فایل `.colt` را انتخاب کنید و **Connect VPN** را بزنید. ویندوز برای تغییر سرویس VPN مجوز مدیر سیستم می‌خواهد. دستور `./client/windows/build.sh` هر دو نسخه را می‌سازد. [نصب WireGuard](https://www.wireguard.com/install/) · [سرویس WireGuard در ویندوز](https://git.zx2c4.com/wireguard-windows/about/docs/enterprise.md)
- **macOS ۱۳ یا جدیدتر.** موتور اتصال را با `brew install wireguard-tools` نصب کنید. با `./client/macos/build.sh` نسخهٔ مشترک مک را بسازید، سپس **COLT.app** را به Applications منتقل کنید. با **Import profile…** فایل را وارد کنید و **Connect VPN** را بزنید. macOS برای تغییر مسیریابی مجوز مدیر سیستم می‌خواهد. [ابزار WireGuard برای مک](https://formulae.brew.sh/formula/wireguard-tools)

خروجی ساخت در `build/clients/` قرار می‌گیرد. COLT از پروفایل واردشده، تنظیمات خصوصی موتور WireGuard را آماده می‌کند. فایل `.colt` را از راهی امن منتقل کنید، چون کلید خصوصی کلاینت را در خود دارد.

### اجرا روی یک سرور لینوکسی با Docker Engine

اسکریپت راه‌اندازی با Docker Engine و بدون Compose هم کار می‌کند. اگر می‌خواهید ایمیج را از قبل بسازید، آن را با `docker save` منتقل کنید و در سرور با `docker load` بخوانید. معماری ساخت، مانند `linux/amd64` یا `linux/arm64`، باید با معماری سرور یکسان باشد.

~~~sh
docker build --target vpn --tag colt:vpn .
sudo ./server/deploy/vpn-docker.sh init --endpoint vpn.example.com:51820
sudo ./server/deploy/vpn-docker.sh enroll --client phone --output /state/phone.colt
sudo env COLT_VPN_BIND_IP=192.168.1.20 ./server/deploy/vpn-docker.sh start
sudo ./server/deploy/vpn-docker.sh stats --watch
~~~

اسکریپت برای COLT یک کانتینر، شبکه و فضای ذخیره‌سازی جدا می‌سازد. هنگام آغاز می‌توانید `COLT_VPN_CPUS` و `COLT_VPN_MEMORY` را تنظیم کنید. برای کپی پروفایل، خروجی دستور `docker exec colt-vpn-gateway cat /state/phone.colt` را در فایلی خصوصی با مجوز `0600` ذخیره کنید.

در EC2، درگاه را روی نشانی IPv4 خصوصی ماشین باز کنید و در گزینهٔ `--endpoint` نشانی عمومی قابل دسترس را بدهید. گروه امنیتی همان ماشین باید اجازهٔ ورود UDP روی درگاه 51820 را از شبکه‌های کلاینت‌ها بدهد. از نشانی عمومی موجود استفاده کنید. اگر نشانی عمومی خودکار تخصیص یافته باشد، ممکن است پس از خاموش و روشن کردن ماشین تغییر کند. ترافیک دروازه بخشی از مصرف عادی EC2 است. [گروه‌های امنیتی EC2](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-security-groups.html) · [نشانی‌های EC2](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-instance-lifecycle.html) · [قیمت‌گذاری EC2](https://aws.amazon.com/ec2/pricing/on-demand/)

## آزمایش قطع کنترل‌شده

انتقالی طولانی‌تر با شناسه‌ای تازه و گزینهٔ `--condition path-loss` شروع کنید. حین انتقال، در ترمینال سوم پاسخ مسیر HTTPS اول را به وضعیت عدم دسترسی تغییر دهید. این دستور پاسخ همان مسیر در COLT را تغییر می‌دهد.

~~~sh
./build/colt-server fault --state var/server \
  --method https-h1 --mode unavailable
~~~

کلاینت می‌تواند انتقال را با همان شناسه روی `https-h2` ادامه دهد. پس از آزمایش، هر دو مسیر را به وضعیت آماده برگردانید.

~~~sh
./build/colt-server fault --state var/server --mode ready
~~~

همچنین می‌توانید حین انتقال یکی از دو برنامه را متوقف و با همان پوشهٔ وضعیت دوباره اجرا کنید. اگر پس از راه‌اندازی دوباره زمان‌های ثبت‌شده در دو بازهٔ زمانی دریافت‌کننده قابل مقایسه نباشند، گزارش مدت بازیابی را «نامشخص» اعلام می‌کند.

## آمار زندهٔ سرور

~~~sh
./build/colt-server stats --state var/server --watch
./build/colt-server stats --state var/server --json
~~~

سرور هر ثانیه آمار محلی را به‌روز می‌کند. برای هر مسیر می‌توانید پروتکل HTTP دریافت‌شده، درخواست‌ها و عملیات، کارهای در حال اجرا، کدهای پاسخ، نوع کلاینت، تلاش‌های دوباره، تعداد بایت‌ها، انتقال‌های کامل‌شده، زمان پردازش درخواست و خطاهای بررسی داده را ببینید. شمارنده‌ها از زمان شروع اجرای فعلی سرور محاسبه می‌شوند. وضعیت آزمایش و حجم وقایع ثبت‌شده هم نمایش داده می‌شود.

## ثبت چرخشی وقایع، گزارش‌ها و بایگانی

سرور، کلاینت خط فرمان و برنامهٔ اندروید هرکدام وقایع را به‌صورت چرخشی نگه می‌دارند. سقف پیش‌فرض برای مجموع وقایع همهٔ آزمایش‌ها در هر پوشهٔ وضعیت **۵۰ مگابایت (۵۰٬۰۰۰٬۰۰۰ بایت)** است. وقتی جا کم شود، بخشی از قدیمی‌ترین وقایع حذف می‌شود. تنظیم سقف در پوشهٔ وضعیت ذخیره می‌شود. فایل‌های آزمایشی و خروجی‌هایی که خودتان ذخیره می‌کنید فضای جداگانه دارند.

برای تغییر سقف در خط فرمان، گزینهٔ `--log-max-mb` را در دستور `colt-server serve` یا در دستورهای `colt-client check` و `run` وارد کنید. در برنامهٔ اندروید گزینهٔ **Log limit** را بزنید. هر دو ابزار خط فرمان دستور `logs` دارند که می‌تواند سقف را تغییر دهد و از وقایع باقی‌مانده خروجی بگیرد.

~~~sh
./build/colt-server logs --state var/server --log-max-mb 20 \
  --experiment first-run --output var/server-events.jsonl
~~~

پس از آزمایش، می‌توانید با وقایع باقی‌ماندهٔ کلاینت و سرور یک گزارش بسازید.

~~~sh
./build/colt-client report --experiment first-run --output var/report.json \
  --log var/client-1/events \
  --log var/server/events
~~~

گزارش مشاهدات دو طرف، پیشرفت تأییدشده، تلاش‌های دوباره، زمان بازیابی و نتیجهٔ بررسی نهایی فایل را نشان می‌دهد. در اندروید با **Export report** می‌توانید مشاهدات کلاینت را برای انتقالی که روی صفحه است و بررسی مسیرهای همان پروفایل ذخیره کنید. شناسه‌های کلاینت و انتقال در گزارش با برچسب‌های موقت جایگزین می‌شوند. پیش از اشتراک‌گذاری، گزارش را مرور کنید. پروفایل‌ها، کلیدهای خصوصی سرور و فایل‌های اصلی ثبت وقایع را در محل خصوصی نگه دارید.

برای بایگانی، از وقایع هر دو طرف خروجی بگیرید. می‌توانید درستی فایل ZIP حاصل را با همان ابزار سرور بررسی کنید.

~~~sh
./build/colt-client logs --state var/client-1 --experiment first-run --output var/client-events.jsonl
./build/colt-server logs --state var/server --experiment first-run --output var/server-events.jsonl
./build/colt-server archive --directory var/archive --experiment first-run \
  --file report.json=var/report.json \
  --file logs/client-1.jsonl=var/client-events.jsonl \
  --file logs/server.jsonl=var/server-events.jsonl

./build/colt-server verify-archive --file var/archive/first-run.zip
./build/colt-server archives --directory var/archive
~~~

## اجرای نمونهٔ مستقل با Docker

فقط به Docker همراه Compose و همین پروژه نیاز دارید. این نمونه ایمیج خودش را می‌سازد و سرور و کلاینت را روی یک شبکهٔ داخلی Docker اجرا می‌کند.

~~~sh
docker compose build server
docker compose run --rm --no-deps server init --state /state --address 10.253.241.10
docker compose run --rm --no-deps server profiles --state /state --out /profiles
docker compose up -d server
docker compose run --rm client
~~~

آماده‌سازی فضای دادهٔ سرور را فقط یک بار انجام دهید. آخرین دستور نتیجهٔ دریافت تأییدشده را چاپ می‌کند. با `docker compose logs server` می‌توانید وضعیت شروع سرور را ببینید. دستور `docker compose down` اجرای نمونه را متوقف می‌کند و فضاهای ذخیره‌سازی نام‌دار آن را نگه می‌دارد. اگر زیرشبکه با شبکهٔ دیگری در Docker تداخل دارد، متغیرهای `COLT_DEMO_SUBNET` و `COLT_DEMO_ADDRESS` را در یک بازهٔ خصوصی آزاد تنظیم کنید و از همان نشانی سرور هنگام آماده‌سازی استفاده کنید.

## دستورها و شبیه‌ساز اختیاری

دستور `colt-client matrix` فهرست آزمایش‌ها را برای کلاینت‌ها و ترتیب مسیرهای انتخاب‌شده می‌سازد تا بتوانید پیش از اجرا آن را بررسی کنید. دستور `colt-client catalog` منابع پژوهشی و وضعیت شواهد هر مورد را نشان می‌دهد. برای دیدن گزینه‌های هر دستور از `--help` استفاده کنید.

برای آزمایش قطع مسیر، ازدست‌رفتن بسته‌ها، تأخیر و ضبط بسته‌ها می‌توانید COLT را در شبیه‌ساز اختیاری اجرا کنید. برای ساخت، اجرا، آزمایش محلی و بسته‌بندی COLT همین مخزن کافی است. [راهنمای محیط شبیه‌ساز](docs/experiments.md) · [نتایج آزمون‌ها](docs/verification.md) · [کتابخانهٔ پژوهشی](https://github.com/irandigitalresistance/censorship-bypass-library)
