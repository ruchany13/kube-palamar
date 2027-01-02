# pgp: PG Provision Manager

Türkçe | [English](pgp.md)

pgp, her biri kendi veritabanına sahip servisler için PostgreSQL'i birden çok ürün ve sunucu üzerinde hazırlar. Her servis için aynı adda bir
login rolü ve bir veritabanı olmasını sağlar ve servisin ihtiyaç duyduğu bağlantı cümlelerini oluşturur.
Yeni veritabanları servis rolüne aittir; mevcut veritabanının sahibi ve diğer rollere açıkça verilmiş
yetkiler değiştirilmez. Bir servis her instance için (hücreler, tenant'lar, shard'lar)
ayrı rol ve veritabanı da alabilir. Her sunucuya izleme, CDC ya da raporlama için kendi rolleri açılabilir. Tekrar çalıştırıldığında eksik nesneler oluşturulur; rol özellikleri, şema sahipliği
ve yetkiler yeniden uygulanır. Rotate seçilmedikçe mevcut parolalar korunur. Var olan veritabanlarında
çalıştırmadan önce etkilerini gözden geçirin.

İki şekilde çalışabilir:

- **Azure Key Vault ile.** pgp admin parolasını `az login` oturumunuzla ortamın vault'undan okur ve her
  servisin bağlantı cümlelerini oraya, External Secrets Operator'ın cluster'a taşıyabileceği secret'lar
  olarak yazar.
- **Onsuz** (varsayılan). pgp hiç Azure gerektirmez. Admin parolasını siz yazarsınız; yeni bağlantı
  cümleleri, ait oldukları yere kopyalamanız için sayfada bir kez gösterilir.

Bu rehber ikisini de anlatıyor.

Rehber, Türkçe arayüzdeki adları kullanır. Arayüz İngilizce açılır; dili **Shared settings** sayfasındaki **Language**
bölümünden, araç tek başına çalışıyorsa kendi üst çubuğundan değiştirebilirsiniz.

## Kurulum

pgp, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/pgp/ altında çalışır. İsteğe bağlıdır: yeni kurulumda onu kurulum sırasında ya da **Ortak ayarlar** sayfasındaki
**Araçlar** bölümünden açın.
Release'lerde yalnızca palamar var. pgp'yi tek başına çalıştırmak için Go 1.26 veya daha yenisiyle
derleyin:

```bash
go install github.com/ruchany13/kube-palamar/cmd/pgp@latest
pgp version
```

Güncellemek için aynı komut yeterli; servis olarak çalışıyorsa ardından `pgp service restart`.

Tek başına pgp'de de palamar'daki komutlar var: `pgp [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` ve `version`. Portu 8767. Servis `PATH` ve
`PGP_*` değişkenlerini hatırlar.

## Başlamadan önce

Gerekenler:

- Makinenizden her PostgreSQL sunucusuna ağ erişimi (VPN, tünel ya da private endpoint).
- PostgreSQL 16 veya daha yenisi ve `CREATEROLE` ile `CREATEDB` yetkisi olan bir admin kullanıcı (Azure
  Database for PostgreSQL'de sunucu admin'inde ikisi de var).
- Yalnızca Key Vault modu için: Azure CLI ([kurulumu](../README_TR.md#gereksinimler)), `az login` ve ortamların vault'larında secret okuma-yazma
  yetkisi.

pgp PostgreSQL ile doğrudan konuşur; `psql` ya da başka bir araca ihtiyaç duymaz.

## Kurmak

**Ayarlar**'ı açın. `~/.config/palamar/pgp.yaml`'ı, ortak `palamar.yaml` varsa da onun pgp kısmını
düzenler. Önceki Python aracını kullandıysanız **İçe aktar** `~/.config/ops/config.yaml`'ı sizin için okur.
**Kaydet**'e basana kadar hiçbir şey yazılmaz; önceki dosya `.bak` olarak saklanır. Bütün alanlar
[examples/pgp.yaml](../examples/pgp.yaml)'da. Eski biçimdeki bir dosya (`product:`, `services:`,
ortamda `postgres: {…}`) hâlâ okunur ve aynı secret adlarıyla yükseltilir. Ayarlar sayfası dosyayı yeni
biçimde kaydeder.

Ayarların dört bölümü var: **sunucular**, **sunucu rolleri**, **layout'lar** ve **ürünler**.

**Key Vault.** Kapalı ya da açık, yukarıya bakın. Açıkken her ortamın bir vault'u olmalıdır.

### Sunucular (servers)

Her PostgreSQL instance'ı için bir kayıt. Birden çok ürün ve ortam aynı sunucuyu paylaşabilir.

| Alan | Ne olduğu |
| --- | --- |
| `vault` | admin parolasının ve sunucu rollerinin parolalarının tutulduğu yer. Varsayılan, sunucuyu kullanan ortamın vault'udur. Farklı vault'lu ortamlar sunucuyu paylaşıyorsa zorunludur |
| `admin_host`, `admin_port` | pgp'nin admin olarak bağlandığı yer (varsayılan port 5432) |
| `admin_user` | admin kullanıcı (varsayılan `pgadmin`) |
| `admin_secret` | admin parolasını tutan Key Vault secret'ının *adı* (varsayılan `platform--postgresql--<sunucu>--admin--Password`) |
| `admin_password_env` | *Local* mod için: parolayı tutan ortam değişkeninin adı |
| `app_host`, `app_port` | servislerin bağlandığı yer, genelde cluster içindeki bir connection pooler |
| `migration_host`, `migration_port` | `host: migration` secret'larının bağlandığı yer (varsayılan admin host) |
| `roles` | bu sunucuda açılacak sunucu rolleri. Her birine isteğe bağlı kendi `secret`'ı ya da `databases`'ı verilebilir |

### Sunucu rolleri (server_roles)

Servislerden ayrı, sunucu başına bir kez açılan roller: OpenTelemetry collector için bir izleme
kullanıcısı, Debezium için bir CDC kullanıcısı ya da salt okunur bir raporlama kullanıcısı gibi. Bir
sunucu, alacağı rolleri `roles` altında listeler.

| Alan | Ne olduğu |
| --- | --- |
| `role` | PostgreSQL rolü (`otel_reader`) |
| `secret` | parolasının secret adı, `{server}` ve `{role}` ile (`platform--otel--postgres--{server}--password`) |
| `server_grants` | üyesi olduğu yerleşik roller: `pg_monitor`, `pg_read_all_stats`, `pg_read_all_settings`, `pg_read_all_data`, `pg_stat_scan_tables` |
| `attributes` | `replication` (CDC için; ayrıca `wal_level=logical` gerekir, değilse pgp uyarır) |
| `settings` | rol ayarları: `statement_timeout`, `idle_in_transaction_session_timeout`, `lock_timeout`, `idle_session_timeout`, `work_mem` |
| `databases` | sunucudaki bütün servis veritabanları için `"*"`, ya da servis rolleri |
| `db_privileges` | o veritabanlarında aldığı yetkiler: `connect`, `usage_schema`, `select_tables`, `select_sequences`. Servisin sonradan açtığı tablo ve sequence'lar da kapsanır |

### Layout'lar

Layout, bir servisin veritabanlarına ve bağlantı cümlelerine nasıl eşlendiğini söyler. Yerleşik
`single` layout'u (varsayılan) rol adında bir veritabanı ve bir `ConnectionStrings--DefaultConnection`
secret'ı açar. `instances`'ı olan bir layout (hücreler, tenant'lar, shard'lar) her instance için bir rol
ve veritabanı açar:

| Alan | Ne olduğu |
| --- | --- |
| `instances` | instance adları (`root`, `pool-01`) |
| `db` | rol ve veritabanı adı, `{role}`, `{instance}` ve `{instance:nodash}` ile (`{role}_{instance:nodash}`) |
| `secrets` | her bağlantı cümlesi için bir kayıt: `key` (`{instance}` ile), `host` (`app` ya da `migration`), `format` (`npgsql` ya da `npgsql-pool`). `extra_scopes`'un kopyaladığı kayıt `primary` olarak işaretlenir; tam olarak bir tane olmalıdır |

### Ürünler (products)

Ürün, secret adlarındaki `<app>`'tir. kvm de aynı ürünleri ve ortamları kullanır. Burada her ortam kendi
sunucusunu `postgres` altında belirtir. Başka sunucularda duran servisler için `postgres_servers` altına
(`{reports: reports-test}`) ek sunucular eklenir.

**Servisler.** Her servisin bir rol adı (`orders`, `billing_api`: küçük harf, rakam ve `_`) vardır. Ayrıca
şunları taşır:

- `kv_scope`: servisin secret adlarındaki kısmı. Varsayılan, `_`'ı `-` yapılmış rol adıdır.
- `layout`.
- `server`: servisin durduğu mantıksal sunucu. Varsayılan, ortamın `postgres`'idir.
- `extra_scopes`: aynı veritabanını okuyan yardımcı servisler için primary bağlantı cümlesini başka
  scope'lara da yazar.

`role_prefix` (örneğin `shop_`) ürünün bütün rollerinin başına eklenir. Başka ürünlerle sunucu paylaşan
ürünler içindir. Bir sunucuda çakışacak adları pgp reddeder.

**Servisleri dosyadan aktar…** bir `services.yaml`'ı ve `{"cells": ["billing_api"]}` gibi bir JSON'ı bir
kez okur ve servisleri ürüne koyar. `services.yaml`'da `role`, `kv_scope`, `cells` ve
`cell_extra_scopes` alanlarını taşıyan bir `services:` listesi, isteğe bağlı olarak da `cells:` bulunur.
Hücreli servisler, verdiğiniz adlı layout'u alır.

## pgp neleri oluşturur

Bir ortamdaki her servis için:

- `LOGIN` özellikli, `CREATEDB` ve `CREATEROLE` özellikleri olmayan bir rol. Yeni rollere yeni bir
  parola verilir. pgp mevcut diğer yetkileri ya da üyelikleri kaldırmaz.
- Aynı adda, sahibi rol olan ve `PUBLIC`'in bütün erişimi kaldırılmış yeni bir veritabanı. Mevcut bir
  veritabanının sahibini değiştirmez, ama veritabanı yetkilerini yeniden uygular. `public` şemasının
  sahibini role çevirir ve `PUBLIC`'in create yetkisini kaldırır. Diğer rollere açıkça verilmiş yetkiler
  silinmez.
- Veritabanını kapsayan her sunucu rolünün `db_privileges` yetkileri.

Sunucunun her sunucu rolü için (*infra* ya da *hepsi* kapsamında) pgp rolü özellikleri, ayarları ve
yetkileriyle açar ve zaten var olan veritabanlarında yetkilerini verir. Önce bunu çalıştırın. Bir
*servis* kapsamındaki bir çalıştırma, veritabanlarını kapsayan sunucu rollerinin var olup olmadığına başlamadan bakar.

Üretilen parolalar 64 rastgele hex karakterdir. pgp, rol yönetimi SQL'ini göndermeden önce
SCRAM-SHA-256 doğrulayıcısını yerelde oluşturur, böylece bu SQL düz parolayı içermez. Veritabanına giriş
ve taşıma güvenliği yine de PostgreSQL sunucusuna ve ayarlanan `sslmode`'a bağlıdır.

## Secret adları

Key Vault açıkken servislerin secret'ları ortamın vault'una yazılır. `<app>` ürün, `<scope>` servisin
scope'udur, anahtar da layout'tan gelir:

```text
<app>-<env>--<scope>--ConnectionStrings--DefaultConnection          tek veritabanlı servis
<app>-<env>--<scope>--ConnectionStrings--Cells--<cell>              ör. cells layout'u, app_host üzerinden
<app>-<env>--<scope>--ConnectionStrings--CellMigrations--<cell>     ör. cells layout'u, migration_host üzerinden
platform--otel--postgres--<sunucu>--password                        bir sunucu rolü, sunucunun vault'unda
```

`npgsql` biçimi `Ssl Mode=VerifyFull` olan bir Npgsql (.NET) bağlantı cümlesidir. `npgsql-pool` biçiminde
`SSL Mode=Require` ve `pool_size`'dan gelen `Maximum Pool Size` (varsayılan 20) bulunur. Bir secret yalnızca
değeri değiştiğinde yazılır, böylece tekrar çalıştırmak sürüm biriktirmez.

## Durum sekmesi

Üstten bir ürün, bir ortam ve ortamın birden çok sunucusu varsa bir sunucu seçin. Key Vault açıkken
tabloda sunucu rolleri ve her servis ile instance'ın secret'ları görünür: ✓ var, ⊘ devre dışı ya da
✗ yok. **Yalnızca eksikler** bitmiş olanları gizler. Satırları işaretleyip **Formu seçili satırlarla doldur** ile tam olarak onları hazırlarsınız.

Key Vault olmadan pgp, secret'lardan neyin var olduğunu anlayamaz. **Veritabanını kontrol et** seçili sunucunun
admin parolasını ister, bağlanır ve hangi rollerin ve veritabanlarının var olduğunu gösterir. Hiçbir şeyi
değiştirmez.

## Hazırlamak

**Provision** sekmesi bir ürün, ortam ve sunucu için bir çalıştırma hazırlar:

- **Kapsam.** İşaretlediğiniz servisler için *servis*, yalnızca sunucu rolleri için *infra*. *hepsi* önce
  sunucu rollerini, sonra ürünün o sunucudaki bütün servislerini hazırlar.
- **Sunucu rolleri.** *infra* ve *hepsi* için hepsi ya da seçtikleriniz.
- **Instance'lar.** Instance'ı olan servislerde hepsi ya da seçtikleriniz.
- **Admin parolası.** *Key Vault* `admin_secret`'ı sunucunun vault'undan okur. *Type it* parolayı sizden
  ister. *Local* onu pgp'nin kendi ortamında `admin_password_env` ile adı verilen değişkenden alır;
  değişken tanımlanmamışsa `PGPASSWORD` veya `~/.pgpass` kullanır. *Saved* bu bilgisayarda kayıtlı olanı
  kullanır (aşağıya bakın). Önerilen kaynak Key Vault'tur.
- **Parolası yenilenecekler.** Var olsalar da yeni parola alması gereken roller.

**Planla**, çalıştırmanın ne yapacağını hiçbir şeyi değiştirmeden gösterir. Komut satırına benzeyen özet
seçimi anlatır; çalıştırılabilir bir pgp komutu değildir. **Çalıştır** başlatır. Prod bir ortamda önce
ortamın adını yazarsınız.

Oturum servisi kurulum sırasında `PGP_*` değişkenlerini, `PATH`'i ve belirli yapılandırma değişkenlerini
alır. `admin_password_env` başka bir değişkeni (örneğin `PGPASSWORD`) gösteriyorsa onu servisin ortamında
ayarlayın; servis kurulumu bu değişkeni otomatik olarak almaz.

## Kayıtlı admin parolaları

Admin parolasını sık yazıyorsanız yanındaki **Bu bilgisayarda hatırla** kutusunu işaretleyin (Provision
formunda ya da **Veritabanını kontrol et** penceresinde). pgp parolayı ancak giriş yapabildikten sonra kaydeder;
yanlış yazılmış bir parola asla saklanmaz. Sonraki seferde admin parolası kaynağı olarak **Kayıtlı**'yı seçin.

Nereye gider:

- **İşletim sisteminin anahtarlığı** (varsa varsayılan budur): macOS Keychain, Windows Credential
  Manager, Linux'ta GNOME Keyring ya
  da KWallet'in Secret Service'i. Her sunucu bir kayıttır: servis `palamar-pgp`, hesap
  `<env>/<admin kullanıcı>@<host>:<port>`. Bunları Keychain Access'te (macOS) ya da Seahorse'ta (GNOME) de
  görüp silebilirsiniz.
- **Şifreli bir dosya**, anahtarlığa ulaşılamayan yerlerde (örneğin masaüstü olmayan bir Linux sunucu):
  `~/.local/state/pgp/passwords.enc` (ya da `$XDG_STATE_HOME/pgp/`), izni 0600 (Windows'ta
  dosyayı kullanıcı klasörünüzün izinleri korur). XChaCha20-Poly1305 ile,
  bir master paroladan Argon2id ile türetilen anahtarla şifrelenir (rastgele salt; değiştirilmiş bir dosya
  fark edilir ve reddedilir). İlk seferde pgp sizden bir master parola seçmenizi ister; yeniden
  başlatmadan sonra bir kez sorar. Türetilen anahtar ve çözülmüş parolalar 15 dakika kullanılmayana
  ya da **Şimdi kilitle**'ye basılana kadar bellekte kalır. Master parola kurtarılamaz: unutursanız **Hepsini sil**'e basın ve parolaları yeniden kaydedin.

`pgp.yaml`'daki `password_store` (ya da `$PGP_PASSWORD_STORE`) depoyu seçer: `auto` (varsayılan:
anahtarlık, yoksa dosya), `keychain` ya da `file`.

`~/.local/state/pgp/saved-keychain.json` ve `saved-file.json` neyin kayıtlı olduğunu (ortam, kullanıcı,
host, port ve tarih) listeler, böylece Ayarlar sayfası gösterebilir; hiçbir zaman parola içermezler.

**Ayarlar → Kayıtlı admin parolaları** kayıtlı sunucuları adlarıyla listeler, birini ya da hepsini siler,
dosyayı kilitler ya da açar. Kayıtlı bir parolayı yalnızca pgp okur; sayfaya asla geri gönderilmez.
Anahtarlık kilitliyse ya da erişimi reddederse pgp bunu söyler; anahtarlığın kilidini açın (macOS'ta
Keychain Access) ve yeniden deneyin.

Her şeyi elle silmek için: anahtarlıktaki `palamar-pgp` kayıtlarını silin (macOS'ta
`security delete-generic-password -s palamar-pgp`, kayıt kalmayana kadar tekrarlayarak), ardından
`~/.local/state/pgp/passwords.enc` ve `~/.local/state/pgp/saved-*.json` dosyalarını silin.

## Çalıştırmalar

**Çalıştırmalar** sekmesi bir çalıştırmayı adım adım, loguyla izler. Her sunucu rolü, servis ya da instance bir adımdır. Hata
veren adım hatasıyla işaretlenir ve çalıştırma orada durur, böylece bir sorunun üstüne başka bir şey
yapılmaz. **Durdur** o anki adımdan sonra durdurma ister; başarısız bir adım yine de kısmi değişiklikler
bırakabilir. Aynı çalıştırma yeniden başlatıldığında seçili adımlar yeniden uygulanır ve eksikler
oluşturulur.

Parolalara ne olur:

- **Key Vault açık.** Yeni bir rol yeni bir parola alır ve vault'a yazılır. Var olan bir rol için pgp
  bağlantı cümlesini vault'tan okur ve hâlâ giriş yapabildiğini kontrol eder. Secret yoksa ya da parola
  yanlışsa adım hata verir ve nedenini söyler; yeni parola vermek için rolü **Parolası yenilenecekler** altında işaretleyin.
  Yeni parola ayarlandıktan sonra vault'a yazma başarısız olursa pgp kalan bağlantı cümlelerini sayfada
  gösterir. Adım içindeki başka hatalar kısmi değişiklik bırakabilir; tekrar denemeden çalıştırmayı inceleyin.
- **Key Vault kapalı.** Yeni bir rol yeni bir parola alır; bağlantı cümleleri çalıştırmanın
  **üretilen değer** kutusunda görünür: **Göster**, **Kopyala**, sakladıktan sonra da **Temizle**. Yalnızca pgp'nin
  belleğinde dururlar ve çalıştırmadan 15 dakika sonra kendiliğinden silinirler. Var olan bir rol
  parolasını korur (pgp onu bilemez); yenisi için rotate edin.

Çalıştırma logları `~/.local/state/pgp/jobs/` altında tutulur ve hiçbir zaman parola içermez.

## Güvenlik

- pgp yalnızca `127.0.0.1` üzerinde dinler ve tarayıcı API isteklerini siteler arası erişime karşı
  korur; diğer yerel süreçler yine de API'yi çağırabilir.
- Hiçbir parola diske düz metin olarak ya da loga yazılmaz. Ayarlarda yalnızca host adları ve admin
  parolasının secret'ının ya da ortam değişkeninin *adı* bulunur.
- Yazdığınız admin parolası o çalıştırma ya da kontrol için kullanılır, sonra bırakılır; **Bu bilgisayarda hatırla**'yı
  işaretlediyseniz işletim sisteminin anahtarlığına ya da şifreli dosyaya şifreli olarak kaydedilir
  ([Kayıtlı admin parolaları](#kayıtlı-admin-parolaları)) ve sayfaya asla geri gönderilmez.
- pgp sizin Azure yetkilerinizle ve PostgreSQL'de admin kullanıcının haklarıyla çalışır.

## Sorun giderme

- **"işletim sistemi anahtarlığı kilitli, erişimi reddetti ya da kullanılamıyor":** anahtarlığın kilidini açın (macOS:
  Keychain Access; GNOME: Seahorse) ya da sistem sorduğunda pgp'ye izin verin. Masaüstü oturumu olmayan
  bir Linux makinede SSH üzerinden Secret Service yoktur: `password_store: file` ayarlayın.
- **"… için kayıtlı admin parolası yok":** anahtar host ve portu içerir, yani sunucu adresi değişince
  parolanın yeniden kaydedilmesi gerekir. **Bu bilgisayarda hatırla** işaretliyken bir kez yazın.
- **"PostgreSQL 16 ya da daha yenisi gerekli":** pgp servis rollerini admin olarak yönetmek için
  `GRANT … WITH INHERIT TRUE, SET TRUE` kullanır; eski sunucularda bu yok.
- **"admin kullanıcısının CREATEDB ve CREATEROLE yetkileri olmalı":** sunucu admin'ini kullanın ya da iki yetkiyi verin.
- **Bağlantı zaman aşımları:** admin host'una makinenizden ulaşılamıyor. VPN'i, sunucunun firewall
  kurallarını ve Ayarlar'daki `sslmode`'u kontrol edin (varsayılan `require`; `disable` yalnızca yerel bir
  test sunucusu için).
- **Bir servis için "password authentication failed":** vault'taki bağlantı cümlesi artık rolle
  eşleşmiyor, genelde biri elle değiştirdiği için. Rolü rotate edin.
- **Key Vault hataları (403):** hesabınızın ortamın vault'unda secret okuma ve yazma yetkisi olmalı.
  Oturum süresi dolduysa `az login`'i yeniden çalıştırın.
