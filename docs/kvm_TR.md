# kvm: Key Vault Manager

Türkçe | [English](kvm.md)

kvm, Azure Key Vault'u daha rahat kullanmanızı sağlayan bir arayüzdür. `az login` oturumunuzla çalışır; portalda
hangi abonelikleri ve vault'ları görüyorsanız burada da onları görürsünüz. Ne kadarını kullanacağınızı siz seçersiniz:

1. **Vault'larınız**: içinde arama yapabildiğiniz bir liste; her değer bir tık uzakta. Yeni kurulum böyle başlar.
2. **Kendi filtreleriniz**: `abc-def*` gibi desenler, listenin üstünde düğme olarak görünür.
3. **Ad düzeni**: secret adlarınız hangi uygulamaya, ortama ve servise ait olduğunu söylüyorsa.

Bunlardan ayrı olarak, [External Secrets Operator](https://external-secrets.io) kullanıyorsanız kvm bir secret'ı
okuyan ExternalSecret'ları sync edebilir.

Rehber, Türkçe arayüzdeki adları kullanır. Arayüz İngilizce açılır; dili **⚙ Shared settings** sayfasındaki **Language**
bölümünden, araç tek başına çalışıyorsa kendi üst çubuğundan değiştirebilirsiniz.

## Kurulum

kvm, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/kvm/ altında çalışır.
Release'lerde yalnızca palamar var. kvm'yi tek başına çalıştırmak için Go 1.26 veya daha yenisiyle
derleyin:

```bash
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
kvm version
```

Güncellemek için aynı komut yeterli; servis olarak çalışıyorsa ardından `kvm service restart`.

Tek başına kvm'de de palamar'daki komutlar var: `kvm [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` ve `version`. Portu 8765. Servis `PATH`,
`KUBECONFIG` ve `KVM_*` değişkenlerini hatırlar; ihtiyaç duyduğu bir CLI'ı taşıdıktan sonra
`kvm service install`'u yeniden çalıştırın.

## Başlamadan önce

Azure CLI ([kurulumu](../README_TR.md#gereksinimler)) ve bir oturum gerekir:

```bash
az login
```

`kubectl` ve kube context'leriniz isteğe bağlıdır; kvm onları yalnızca ExternalSecret'ları bulmak ve
senkronize etmek için kullanır.

Hızlıca bakmak için `kvm --open` ile başlatın, günlük kullanım için servis olarak kurun:

```bash
kvm service install --open
```

Sonra http://127.0.0.1:8765 adresini yer imlerine ekleyin. Başka bir port için `--port` verin.

## Bir vault'a göz atmak

Üstten bir subscription, soldan bir vault seçin. kvm yalnızca secret'ların *adlarını ve metadata'sını*
listeler; bir değer ancak siz istediğinizde okunur.

- Arama kutusu adın bir kısmıyla eşleşir. İçinde `*` varsa adın tamamına bakar: `abc-def*`, `abc-def` ile başlayan
  adları bulur. Düzenli ifade için **regex**'i işaretleyin.
- Listenin üstündeki düğmeler [filtrelerinizdir](#filtreler).
- Durum filtresi açık ya da kapalı secret'ları gösterir.
- kvm listeyi bellekte tutar. Başka yerden (portal, CLI) yapılan değişiklikler **↻ Yenile**'den sonra
  görünür.

Bir secret'a tıklayınca ayrıntıları açılır: sürümleri, tag'leri ve content type'ı. **👁 Değeri göster** güncel değeri okur ve 30
saniye sonra yeniden gizler.

## Filtreler

Filtre, listenin üstünde duran ve kaç secret bulduğunu gösteren bir düğmedir. Arama kutusuna `abc-def*` gibi bir desen
yazıp **☆ Filtre olarak kaydet**'e basın ya da Ayarlar'daki **Filtreler** bölümünden ekleyin. `*` herhangi bir metnin
yerine geçer; büyük ve küçük harf fark etmez.

Filtreye bir ad verebilirsiniz: `platform--*` deseni *Infra* olarak görünebilir. Bu ad yalnızca düğmenin adıdır;
vault'taki secret'ların adı değişmez. Bir vault'ta hiçbir şey bulmayan filtre orada görünmez.

```yaml
keyvault:
  filters:
    - {match: "platform--*", label: Infra}
    - {match: "abc-def*"}
```

## Secret oluşturmak ve güncellemek

**+ Yeni secret** bir ad ve bir değer ister. Ad zaten varsa, silinmiş bir secret'a aitse ya da değerin başında veya
sonunda boşluk varsa uyarır.

Bir değeri değiştirmek için secret'ı açıp yeni değer girin; Key Vault eski değeri önceki versiyon olarak
saklar. Content type ve tag'ler siz değiştirmedikçe korunur.

## Toplu işlemler

Listede secret'ları işaretleyin (ya da **Listelenenlerin hepsini seç**) ve beliren çubukla bir seferde en fazla 500
tanesini kapatın, açın ya da silin. Sonuç hangilerinin başarılı olduğunu gösterir.

Silinen secret'lar **Silinenler** sekmesine düşer. Oradan **Geri yükle** ile geri alabilir ya da vault'ta purge
koruması yoksa **Kalıcı sil** ile kalıcı olarak silebilirsiniz. Purge geri alınamaz.

## ExternalSecret'lar ve force-sync

kvm bir secret'ın ayrıntılarından, cluster'larınızda onu okuyan ExternalSecret'ları durumları ve son
senkronizasyon zamanlarıyla gösterebilir. Bir değeri değiştirdikten sonra **force-sync**, bu
ExternalSecret'lardan yenileme aralıklarını beklemeden hemen tazelenmelerini ister; böylece pod'lar yeni
değere daha erken kavuşur. Uygulamanızın değeri yine de yeniden okuması gerekir, genelde bir restart ile.

kubectl kurulu değilse ya da Ayarlar'dan kapattıysanız bu bölüm görünmez. Vault'u okuyan bir cluster yoksa kvm bunu bir
kez söyler, sonra **↻ Yenile**'ye basana kadar o vault için bölümü gizler.

## Ad düzeni

Birçok ekip secret'larına, hangi uygulamaya, ortama ve servise ait olduğunu söyleyen adlar verir. Ayarlar'da **Secret
adlarım bir düzen izliyor**'u işaretlerseniz kvm bu adları okur. Her uygulama ve ortam için bir filtre ve bir scope
sütunu gösterir, adları parçalarından kurar, ortamları karşılaştırır ve hangi değerin hangisinin yerine geçtiğini söyler.

Kapattığınızda bunların hepsi gizlenir, yazdıklarınız saklanır. Yalnızca kvm'nin görünümü değişir: production koruması ve
pgp'nin yazdığı adlar aynı kalır. Ayarın dosyadaki adı `use_naming`'dir. Bu ayarın yazılmadığı bir dosyada düzen,
eskiden olduğu gibi açıktır; hiç dosyası olmayan bir kurulumda kapalı başlar.

kvm secret adlarından anlam çıkarır. [Kendi kuralınızı](#kendi-adlarınız) yazmadıysanız bir ad `--` ile ayrılmış
üç parçadan oluşur:

```text
<app>-<env>--common--<config-path>      uygulamanın bütün servisleri için ortak
<app>-<env>--<service>--<config-path>   tek bir servis; ortak değeri ezer
platform--<component>--<secret-path>    altyapı, bir uygulamaya bağlı değil
```

Örneğin `shop-prod--common--ConnectionStrings--Default`, *prod*'daki *shop*'un bütün servisleri için
`ConnectionStrings:Default` ayarıdır; `shop-prod--api--ConnectionStrings--Default` ise bunu yalnızca *api*
servisi için ezer. Uygulama ve ortam adlarında yalnızca küçük harf ve rakam bulunur.

Kurala uymayan adlar da çalışır; kvm onları yalnızca "Kural dışı" olarak gösterir.

### Adları parçalarından kurmak

Düzen açıkken **+ Yeni secret** adı sizin için kuran bir form açar: app-env'i, bir scope'u (`common`, mevcut bir servis
ya da yenisi) ve config anahtarını seçin. Anahtarı uygulamanızın okuduğu şekilde yazabilirsiniz,
`ConnectionStrings:Default` ya da `ConnectionStrings__Default`; kvm onu `ConnectionStrings--Default`'a
çevirir. Önizleme son adı gösterir; aynı adda bir secret, silinmiş bir secret'ın adı ya da başında/sonunda
boşluk olan bir değer için uyarır. Kural dışındaki adlar için **Tam adı kendim yazacağım**'ı geçin.
kvm ürettiği her adı yazmadan önce geri okur: aynı uygulama, ortam, scope ve key'i vermeyen bir ad, örneğin
`Api_v2` scope'uyla kurulan bir ad, kabul edilmez.

**Birden fazla ortama aynı anda:** uygulama Ayarlar'da tanımlıysa (aşağıya bakın) form uygulamanın
bütün ortamlarını listeler. İstediklerinizi işaretleyip her birine ayrı değer verin ya da **Seçili bütün ortamlarda aynı değer**'i işaretleyin. kvm her ortam için, kendi vault'unda bir secret oluşturur.

### Ortamları karşılaştırmak

**⇄ Ortamları karşılaştır** "test'te olup prod'da eksik olan ne?" sorusunu cevaplar. Bir uygulama ve bir *base*
ortam seçin. kvm base ortamın her secret'ını alır, scope'unu ve key'ini diğer ortamların
vault'larında arar. Her hücre secret'ın orada olup olmadığını, kapalı mı eksik mi olduğunu
gösterir. Yalnızca adlar karşılaştırılır, değerler asla okunmaz.

- **Scope'a göre** tabloyu tek bir servise daraltır.
- **Yalnızca eksik / devre dışı olanlar** her yerde sorunsuz olan satırları gizler.
- Başka ortamlarda olup base ortamda olmayan secret'lar ayrıca listelenir.
- **Markdown olarak kopyala** tabloyu kopyalar; bir ticket ya da review için kullanışlıdır.

Karşılaştırmanın her ortamın vault'unu bilmesi gerekir; Ayarlar bunun için var.

### Kendi adlarınız

Ekibiniz secret'ları başka türlü adlandırıyorsa bunu Ayarlar'daki **Secret adları** bölümünde ya da
`palamar.yaml` dosyasının `naming:` bölümünde belirtin (kvm ortak dosya olmadan çalışıyorsa `kvm.yaml`'da).
Hepsi isteğe bağlıdır; yazmadığınız her alan buradaki değerini korur:

```yaml
naming:
  template: "{app}-{env}--{scope}--{key}"
  regex: ""
  shared_scope: common
  groups:
    - {prefix: platform, label: Infra}
  k8s_secrets:
    shared: shared-secrets
    service: "{scope}-secrets"
```

- **`template`** bir uygulamanın secret adlarının düzenidir. Yeni adlar her zaman buradan üretilir. `{app}`,
  `{env}`, `{scope}` ve `{key}` birer kez geçmeli ve aralarında en az bir tire olmalıdır, örneğin
  `{env}-{app}--{scope}--{key}`. Uygulama ya da ortam adında tek tire (`my-shop`) yalnızca yanında `--`
  dışında bir şey yoksa kullanılabilir, `{app}--{env}--{scope}--{key}` düzenindeki gibi.
- **`regex`** şablonun tek başına okuyamadığı adlar içindir. `app`, `env`, `scope` ve `key` adlı gruplar
  gereklidir, adın tamamıyla eşleşmelidir ve [Go'nun yazımını](https://pkg.go.dev/regexp/syntax) kullanır
  (lookahead yoktur). Yalnızca adların nasıl okunduğunu değiştirir:
  `(?P<app>shop|web)-(?P<env>test|prod)--(?P<scope>.+?)--(?P<key>.+)`.
- **`shared_scope`** değerleri uygulamanın bütün servislerine giden scope'tur.
- **`groups`** bir uygulamaya ait olmayan secret'ların ön ekleridir: her düzende `<ön ek>--<bileşen>--<yol>`.
  `groups: []` hiç grubunuz olmadığı anlamına gelir. Etiket, filtrede görünen addır.
- **`k8s_secrets`** ExternalSecret'larınızın yazdığı Kubernetes secret'larıdır. kvm bu adları yalnızca gösterir;
  `{app}`, `{env}` ve `{scope}` kullanabilirsiniz.

Kaydederken hepsi denetlenir: geri okunamayan bir şablon, uygulamalarınız ve ortamlarınız için şablonla
uyuşmayan bir regex, Key Vault'un 127 karakter sınırını aşan bir ad, iki kez yazılmış bir grup ya da bir
uygulamanın ön ekine benzeyen `shop-test` gibi bir grup kabul edilmez. Dosya elle yanlış düzenlenirse kvm
secret'lar yerine nedenini gösterir ve *Hiçbir zaman production değil* listesinde olmayan her vault'u
production sayar.

`template` ya da `regex` ayarlıyken pgp henüz Key Vault'a yazamaz; başka adlar kullanmak yerine bunu söyler.

## Ayarlar

**⚙ Ayarlar**, `~/.config/palamar/kvm.yaml`'ı, ortak `palamar.yaml` varsa da onun kvm'ye ait kısmını
düzenler (sayfa hangisi olduğunu söyler). Kaydederken önceki dosya `.bak` olarak saklanır ve kvm
değişikliği hemen görür. Ortak dosyada bir uygulamanın ortamları ve vault'ları, palamar'ın **⚙ Ortak ayarlar** sayfasının ve pgp'nin de gördüğü ürün ve ortamlardır; `prod: true` bir ortamın vault'u prod
sayılır.

**Filtreler.** [Filtrelerinizin](#filtreler) desenleri ve görünen adları.

**Kubernetes.** ExternalSecret'ları ve force-sync'i açar ya da kapatır (`external_secrets`). Bir vault'u okuyan
ExternalSecret'ları bulmak için kvm'nin cluster'ı bilmesi gerekir. *Kube context'leri* altında kayıt yoksa context'leriniz
arasında vault'u gösteren bir ClusterSecretStore arar; bir kayıt bu aramayı atlar.

**Ad düzeni.** [Ad düzenini](#ad-düzeni) açar ya da kapatır. Uygulamalar ve [secret adları](#kendi-adlarınız) yalnızca
düzen açıkken görünür.

**Uygulamalar.** Her uygulama için bir kart: adı (secret öneki) ve vault'larıyla birlikte ortamları,
karşılaştırma sütunlarında görmek istediğiniz sırayla. İki ortam aynı vault'u paylaşabilir, örneğin test
ve stage. Vault alanları mevcut subscription'daki vault'ları önerir, ama herhangi bir ad yazabilirsiniz.

```yaml
apps:
  shop:
    test: kv-shop-test-01
    stage: kv-shop-test-01
    prod: kv-shop-prod-01
```

**Production koruması.** Prod bir vault'a yazmak (oluşturma, güncelleme, açma, kapatma, silme, geri alma,
purge) vault'un adını yazmanızı ister. kvm bir vault'un prod olup olmadığını tahmin eder: adında `prod`
geçiyorsa, içinde `<app>-prod--` secret'ları varsa ya da adında `dev`, `test` veya `tst` yoksa. Kendi şablonunuz ya
da regex'iniz varsa ortamı `prd` olan ya da `prod` ile başlayan secret'lar da sayılır. Sayfadaki
iki liste şüpheyi ortadan kaldırır: *Her zaman production* ve *Hiçbir zaman production değil*.

```yaml
keyvault:                   # kvm.yaml'da bu anahtarlar en üst düzeydedir
  use_naming: true
  external_secrets: true
```

**Eski ayarları içe aktarmak.** Eski Python araçlarından (ops-portal / opskit) kalan
`~/.config/ops/config.yaml` varsa sayfa onu içe aktarmayı önerir: product'lar uygulama olur, `prod: true`
ortamların vault'ları prod vault olur, tek bir context'ten okunan vault o context'i alır. Sonucu gözden
geçirip **Kaydet**'e basana kadar hiçbir şey yazılmaz.

## Güvenlik

- kvm yalnızca `127.0.0.1` üzerinde dinler ve tarayıcı API isteklerini siteler arası erişime karşı
  korur; diğer yerel süreçler yine de API'yi çağırabilir.
- Secret değerleri asla önbelleğe alınmaz ya da diske yazılmaz; gösterilen bir değer 30 saniye sonra
  gizlenir.
- kvm sizin Azure yetkilerinizle çalışır. Portalda okuyamadığınız bir vault burada da okunamaz.

## Sorun giderme

- **"Azure CLI (az) not found" ya da subscription yok:** Azure CLI'ı kurup `az login` çalıştırın. Servis
  olarak çalışırken kvm, `kvm service install` çalıştırdığınız andaki `PATH`'i kullanır; `az`'ı başka yere
  taşıdıysanız servisi yeniden kurun.
- **Ortamları karşılaştır düğmesi ve scope'lar yok:** Ayarlar'dan [ad düzenini](#ad-düzeni) açın.
- **Ortamları karşılaştır "Henüz uygulama tanımlanmadı" diyor:** uygulamayı Ayarlar'a ekleyin.
- **Oluşturma formu diğer ortamları sunmuyor:** seçtiğiniz app-env, Ayarlar'daki hiçbir uygulamanın
  eşlemesinde yok.
- **Bir vault'ta 403:** hesabınızın o vault'a veri erişimi yok (RBAC rolü ya da access policy).
