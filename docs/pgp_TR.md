# pgp: PG Provision Manager

Türkçe | [English](pgp.md)

pgp, her biri kendi veritabanına sahip servisler için PostgreSQL'i hazırlar. Her servis için aynı adda bir
login rolü ve o role ait, başka herkese kapalı bir veritabanı olmasını sağlar ve servisin ihtiyaç duyduğu
bağlantı cümlelerini oluşturur. *Hücrelere* (cell) bölünmüş servislerde her hücre için ayrı bir rol ve
veritabanı açılır. Tekrar çalıştırmak güvenlidir: var olan olduğu gibi kalır, yalnızca eksik olan
oluşturulur.

İki şekilde çalışabilir:

- **Azure Key Vault ile.** pgp admin parolasını `az login` oturumunuzla ortamın vault'undan okur ve her
  servisin bağlantı cümlelerini oraya, External Secrets Operator'ın cluster'a taşıyabileceği secret'lar
  olarak yazar.
- **Onsuz** (varsayılan). pgp hiç Azure gerektirmez. Admin parolasını siz yazarsınız; yeni bağlantı
  cümleleri, ait oldukları yere kopyalamanız için sayfada bir kez gösterilir.

Bu rehber ikisini de anlatıyor.

## Kurulum

pgp, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/pgp/ altında çalışır. Tek başına kurmak için arşivini
[Releases](https://github.com/ruchany13/kube-palamar/releases) sayfasından alın; bu komutlar makinenize
uygun en son sürümü seçer:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/pgp_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "pgp_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "pgp_${VERSION}_${OS}_${ARCH}/pgp" /usr/local/bin/
pgp version
```

Güncellemek için aynı komutlar yeterli; servis olarak çalışıyorsa ardından `pgp service restart`. Go ile
`go install github.com/ruchany13/kube-palamar/cmd/pgp@latest` da olur.

Tek başına pgp'de de palamar'daki komutlar var: `pgp [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` ve `version`. Portu 8767. Servis `PATH` ve
`PGP_*` değişkenlerini hatırlar.

## Başlamadan önce

Gerekenler:

- Makinenizden her PostgreSQL sunucusuna ağ erişimi (VPN, tünel ya da private endpoint).
- PostgreSQL 16 veya daha yenisi ve `CREATEROLE` ile `CREATEDB` yetkisi olan bir admin kullanıcı (Azure
  Database for PostgreSQL'de sunucu admin'inde ikisi de var).
- Yalnızca Key Vault modu için: Azure CLI, `az login` ve ortamların vault'larında secret okuma-yazma
  yetkisi.

pgp PostgreSQL ile doğrudan konuşur; `psql` ya da başka bir araca ihtiyaç duymaz.

## Kurmak

**⚙ Settings**'i açın. `~/.config/palamar/pgp.yaml`'ı, ortak `palamar.yaml` varsa da onun pgp'ye ait
kısmını düzenler. Eski Python aracını kullandıysanız **Import** sizin için `~/.config/ops/config.yaml`'ı
okur. **Save**'e basana kadar hiçbir şey yazılmaz; önceki dosya `.bak` olarak saklanır.

**Product.** Uygulamanın adı; pgp'nin yazdığı secret adlarındaki `<app>` da budur.

**Key Vault.** Kapalı ya da açık, yukarıya bakın. Açıkken her ortamın bir vault'u olmalı.

**Environments.** Her ortam için bir blok:

| Alan | Anlamı |
| --- | --- |
| `admin_host`, `admin_port` | pgp'nin admin olarak bağlandığı yer (varsayılan port 5432) |
| `admin_user` | admin kullanıcı (varsayılan `pgadmin`) |
| `admin_secret` | admin parolasını tutan Key Vault secret'ının *adı* (varsayılan `platform--postgresql--<env>--admin--Password`) |
| `admin_password_env` | *Local* modu için: parolayı tutan ortam değişkeninin adı |
| `app_host`, `app_port` | servislerin bağlandığı yer, genelde cluster içindeki bir connection pooler |
| `migration_host`, `migration_port` | hücre migration'larının bağlandığı yer (varsayılan admin host'u) |
| `otel_name` | `platform--otel--postgres--<otel_name>--password` içindeki ad (varsayılan ortamın adı) |
| `prod` | çalıştırmadan önce ortamın adını yazmanız istenir |

**Services.** Her servis için bir rol adı (`orders`, `billing_api`: küçük harf, rakam ve `_`). *Scope*,
servisin secret adlarındaki kısmıdır; varsayılanı `_`'ları `-` yapılmış rol adıdır. Her hücre için ayrı
veritabanı olan bir serviste **cells**'i işaretleyin; rolleri o zaman `<rol>_<hücre>` olur
(`billing_api_pool01`). *Extra scopes*, hücre bağlantı cümlesini aynı veritabanını okuyan yardımcı
servisler için başka scope'lara da yazar.

**Cells.** Hücre adlarının listesi (`root`, `pool-01`).

Servisleri ve hücreleri sayfada listelemek yerine pgp'yi başka bir repoda tutulan dosyalara
yönlendirebilirsiniz: `services_file` (aynı biçimde bir `services:` listesi, isteğe bağlı `cells:` olan
bir YAML) ve `cells_file` (`{"cells": [...]}` biçiminde bir JSON). pgp bunları her istekte yeniden okur.

## pgp neleri oluşturur

Bir ortamdaki her servis için:

- `LOGIN` dışında hiçbir yetkisi olmayan (`CREATEDB` yok, `CREATEROLE` yok) ve yeni bir parolası olan bir
  rol.
- Aynı adda, o role ait ve `PUBLIC`'ten bütün erişimi alınmış bir veritabanı. `public` şeması rolündür ve
  başka kimse içinde nesne oluşturamaz.
- OpenTelemetry collector'ın istatistik okuyabilmesi için `otel_reader`'a veritabanında `CONNECT`.

Ortam başına bir kez (*infra* ya da *all* scope'u) pgp ayrıca `otel_reader`'ı oluşturur: `pg_monitor`
yetkisi ve kısa statement timeout'ları olan bir izleme rolü. Önce bunu çalıştırın: bir *service*
çalıştırması başlamadan `otel_reader`'ın var olup olmadığına bakar.

Parolalar 64 rastgele hex karakterdir. pgp onları göndermeden önce makinenizde SCRAM-SHA-256 olarak
hash'ler; böylece düz parola sunucuya gitmez ve loglarına düşmez.

## Secret adları

Key Vault açıkken bunlar ortamın vault'una yazılır (`<app>` ürün, `<scope>` servisin scope'u):

```text
<app>-<env>--<scope>--ConnectionStrings--DefaultConnection          tek veritabanlı bir servis
<app>-<env>--<scope>--ConnectionStrings--Cells--<cell>              bir hücre, app_host üzerinden
<app>-<env>--<scope>--ConnectionStrings--CellMigrations--<cell>     bir hücre, migration_host üzerinden
platform--otel--postgres--<otel_name>--password                     otel_reader'ın parolası
```

`DefaultConnection`, `Ssl Mode=VerifyFull` ile bir Npgsql bağlantı cümlesidir; hücre cümlelerinde
`SSL Mode=Require` ve `cell_pool_size`'dan gelen `Maximum Pool Size` (varsayılan 20) bulunur. Bir secret
yalnızca değeri değiştiğinde yazılır; tekrar çalıştırmak versiyon biriktirmez.

## Status sekmesi

Üstten bir ortam seçin. Key Vault açıkken tablo her servisi ve hücreyi secret'larıyla gösterir: var,
disable ya da eksik. **Only missing** tamam olanları gizler. Satırları işaretleyip **Fill the form with
the selected rows** ile tam olarak onları hazırlatabilirsiniz.

Key Vault yokken pgp neyin var olduğunu secret'lardan anlayamaz. **Check database** admin parolasını
ister, bağlanır ve hangi rollerin ve veritabanlarının var olduğunu gösterir. Hiçbir şeyi değiştirmez.

## Hazırlamak

**Provision** sekmesi bir çalıştırma hazırlar:

- **Scope.** İşaretlediğiniz servisler için *service*, yalnızca `otel_reader` için *infra*, her şey için
  *all*.
- **Cells.** Hücreli servislerde bütün hücreler ya da seçtikleriniz.
- **Admin parolası.** *Key Vault* `admin_secret`'ı vault'tan okur, *Type it* sizden ister, *Local* onu
  pgp'nin kendi ortamındaki, `admin_password_env` ile adı verilen değişkenden alır, *Saved* ise bu
  bilgisayarda kayıtlı olanı kullanır (aşağıya bakın). Önerilen kaynak Key Vault'tur.
- **Rotate.** Var olsalar da yeni parola alması gereken roller.

**Plan**, çalıştırmanın ne yapacağını hiçbir şeye dokunmadan hem cümlelerle hem de karşılığı olan komut
satırıyla gösterir. **Run** başlatır. Prod bir ortamda önce ortamın adını yazarsınız.

## Kayıtlı admin parolaları

Admin parolasını sık yazıyorsanız yanındaki **Remember on this computer** kutusunu işaretleyin (Provision
formunda ya da **Check database** penceresinde). pgp parolayı ancak giriş yapabildikten sonra kaydeder;
yanlış yazılmış bir parola asla saklanmaz. Sonraki seferde admin parolası kaynağı olarak **Saved**'i seçin.

Nereye gider:

- **İşletim sisteminin anahtarlığı** (varsa varsayılan budur): macOS Keychain, Linux'ta GNOME Keyring ya
  da KWallet'in Secret Service'i. Her sunucu bir kayıttır: servis `palamar-pgp`, hesap
  `<env>/<admin kullanıcı>@<host>:<port>`. Bunları Keychain Access'te (macOS) ya da Seahorse'ta (GNOME) de
  görüp silebilirsiniz.
- **Şifreli bir dosya**, anahtarlığa ulaşılamayan yerlerde (örneğin masaüstü olmayan bir Linux sunucu):
  `~/.local/state/pgp/passwords.enc` (ya da `$XDG_STATE_HOME/pgp/`), izni 0600. XChaCha20-Poly1305 ile,
  bir master paroladan Argon2id ile türetilen anahtarla şifrelenir (rastgele salt; değiştirilmiş bir dosya
  fark edilir ve reddedilir). İlk seferde pgp sizden bir master parola seçmenizi ister; yeniden
  başlatmadan sonra bir kez sorar. pgp yalnızca türetilen anahtarı bellekte tutar ve 15 dakika
  kullanılmazsa ya da **Lock now**'a basınca unutur. Master parola kurtarılamaz: unutursanız **Delete
  all**'a basın ve parolaları yeniden kaydedin.

`pgp.yaml`'daki `password_store` (ya da `$PGP_PASSWORD_STORE`) depoyu seçer: `auto` (varsayılan:
anahtarlık, yoksa dosya), `keychain` ya da `file`.

`~/.local/state/pgp/saved-keychain.json` ve `saved-file.json` neyin kayıtlı olduğunu (ortam, kullanıcı,
host, port ve tarih) listeler, böylece Settings sayfası gösterebilir; hiçbir zaman parola içermezler.

**Settings → Saved admin passwords** kayıtlı sunucuları adlarıyla listeler, birini ya da hepsini siler,
dosyayı kilitler ya da açar. Kayıtlı bir parolayı yalnızca pgp okur; sayfaya asla geri gönderilmez.
Anahtarlık kilitliyse ya da erişimi reddederse pgp bunu söyler; anahtarlığın kilidini açın (macOS'ta
Keychain Access) ve yeniden deneyin.

Her şeyi elle silmek için: anahtarlıktaki `palamar-pgp` kayıtlarını silin (macOS'ta
`security delete-generic-password -s palamar-pgp`, kayıt kalmayana kadar tekrarlayarak), ardından
`~/.local/state/pgp/passwords.enc` ve `~/.local/state/pgp/saved-*.json` dosyalarını silin.

## Çalıştırmalar

**Runs** sekmesi bir çalıştırmayı adım adım, loguyla izler. Her servis ya da hücre bir adımdır. Hata
veren adım hatasıyla işaretlenir ve çalıştırma orada durur, böylece bir sorunun üstüne başka bir şey
yapılmaz. **Stop** çalıştırmayı o anki adımdan sonra bitirir; bir rol asla yarım kalmaz. Aynı
çalıştırmayı yeniden başlatmak biteni atlar, eksik olanı tamamlar.

Parolalara ne olur:

- **Key Vault açık.** Yeni bir rol yeni bir parola alır ve vault'a yazılır. Var olan bir rol için pgp
  bağlantı cümlesini vault'tan okur ve hâlâ giriş yapabildiğini kontrol eder. Secret yoksa ya da parola
  yanlışsa adım hata verir ve nedenini söyler; yeni parola vermek için rolü **Rotate** altında işaretleyin.
  Parola değiştikten sonra vault'a yazmak başarısız olursa yeni bağlantı cümleleri sayfada gösterilir,
  böylece asla kaybolmazlar.
- **Key Vault kapalı.** Yeni bir rol yeni bir parola alır; bağlantı cümleleri çalıştırmanın
  **Credentials** kutusunda görünür: **Show**, **Copy**, sakladıktan sonra da **Clear**. Yalnızca pgp'nin
  belleğinde dururlar ve çalıştırmadan 15 dakika sonra kendiliğinden silinirler. Var olan bir rol
  parolasını korur (pgp onu bilemez); yenisi için rotate edin.

Çalıştırma logları `~/.local/state/pgp/jobs/` altında tutulur ve hiçbir zaman parola içermez.

## Güvenlik

- pgp yalnızca `127.0.0.1` üzerinde dinler ve yalnızca kendi sayfasından gelen istekleri kabul eder.
- Hiçbir parola diske düz metin olarak ya da loga yazılmaz. Ayarlarda yalnızca host adları ve admin
  parolasının secret'ının ya da ortam değişkeninin *adı* bulunur.
- Yazdığınız admin parolası o çalıştırma ya da kontrol için kullanılır, sonra bırakılır; **Remember**'ı
  işaretlediyseniz işletim sisteminin anahtarlığına ya da şifreli dosyaya şifreli olarak kaydedilir
  ([Kayıtlı admin parolaları](#kayıtlı-admin-parolaları)) ve sayfaya asla geri gönderilmez.
- pgp sizin Azure yetkilerinizle ve PostgreSQL'de admin kullanıcının haklarıyla çalışır.

## Sorun giderme

- **"the OS keychain is locked, refused access or is not available":** anahtarlığın kilidini açın (macOS:
  Keychain Access; GNOME: Seahorse) ya da sistem sorduğunda pgp'ye izin verin. Masaüstü oturumu olmayan
  bir Linux makinede SSH üzerinden Secret Service yoktur: `password_store: file` ayarlayın.
- **"No admin password is saved for …":** anahtar host ve portu içerir, yani sunucu adresi değişince
  parolanın yeniden kaydedilmesi gerekir. **Remember** işaretliyken bir kez yazın.
- **"PostgreSQL 16 or newer is required":** pgp servis rollerini admin olarak yönetmek için
  `GRANT … WITH INHERIT TRUE, SET TRUE` kullanır; eski sunucularda bu yok.
- **"the admin user needs CREATEDB and CREATEROLE":** sunucu admin'ini kullanın ya da iki yetkiyi verin.
- **Bağlantı zaman aşımları:** admin host'una makinenizden ulaşılamıyor. VPN'i, sunucunun firewall
  kurallarını ve Settings'teki `sslmode`'u kontrol edin (varsayılan `require`; `disable` yalnızca yerel bir
  test sunucusu için).
- **Bir servis için "password authentication failed":** vault'taki bağlantı cümlesi artık rolle
  eşleşmiyor, genelde biri elle değiştirdiği için. Rolü rotate edin.
- **Key Vault hataları (403):** hesabınızın ortamın vault'unda secret okuma ve yazma yetkisi olmalı.
  Oturum süresi dolduysa `az login`'i yeniden çalıştırın.
