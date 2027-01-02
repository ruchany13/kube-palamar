# kvm: Key Vault Manager

Türkçe | [English](kvm.md)

kvm, Azure Key Vault'u daha rahat kullanmanızı sağlayan bir arayüzdür. `az login` çalıştırın, kvm'yi açın, bir vault
seçin: secret'larınızı arayabilir, okuyabilir ve düzenleyebilirsiniz. Önceden bir şey ayarlamanız gerekmez.

Rehber, Türkçe arayüzdeki adları kullanır. Arayüz İngilizce açılır; dili **Shared settings** sayfasındaki **Language**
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

- Arama kutusu adın bir kısmıyla eşleşir. Düzenli ifade için **regex**'i işaretleyin.
- Listenin üstündeki düğmeler [filtrelerdir](#filtre-düğmeleri).
- Durum filtresi açık ya da kapalı secret'ları gösterir.
- kvm listeyi bellekte tutar. Başka yerden (portal, CLI) yapılan değişiklikler **Yenile**'den sonra
  görünür.

Bir secret'a tıklayınca ayrıntıları açılır: sürümleri, tag'leri ve content type'ı. **Değeri göster** güncel değeri okur ve 30
saniye sonra yeniden gizler.

## Test mi, prod mu?

Bir vault'u ilk açtığınızda kvm, test için mi prod mu olduğunu sorar. Bir cevap önerir; **Kaydet**'e basın. Kaydedene
kadar vault prod sayılır. Emin değilseniz prod'da bırakın.

Prod bir vault'ta kvm, bir şeyi değiştirmeden önce vault'un adını yazmanızı ister. Cevabınızı vault adının yanındaki
**Test** ya da **Prod** yazısına tıklayarak ya da Ayarlar'daki vault listesinden değiştirebilirsiniz. Ortamı
`palamar.yaml`'da `prod` olarak işaretli bir vault prod olarak başlar. Aynı işareti pgp de kullanıyorsa kvm bunu söyler
ve vault'u test yapmadan önce adını yazmanızı ister. **Prod**'u seçmek, vault'u kullanan bütün ortamları
`palamar.yaml`'da `prod` olarak işaretler. Böylece pgp de onay ister, yanlışlıkla seçilen **Test** de tamamen geri alınır.

Bu soruyu Ayarlar'daki **Vault'lar** bölümünden kapatabilirsiniz. Yeniden açana kadar kvm kırmızı bir şerit gösterir ve
bir secret'ı kalıcı olarak silmeden önce yine sorar. Yalnızca kvm etkilenir.

## Filtre düğmeleri

kvm, secret adlarınızın ortak başlangıçlarına bakıp en az 5 secret'ta ve vault'un en az %5'inde geçenler için en fazla
sekiz düğme çıkarır; örneğin `mail-host` ve `mail-port`
için **mail**. Düğmedeki kalemle ona başka bir ad verebilir ya da onu gizleyebilirsiniz. Vault'taki secret'ların adı
değişmez.

Kendi düğmeniz için bir şey arayıp **Filtre olarak kaydet**'e basın. Ayarlar'dan da adların
başladığı metni yazarak düğme ekleyebilirsiniz.

Düğmelerin yanındaki **Filtreleri gizle** hepsini kapatır; **Filtreleri göster** onları verdiğiniz adlarla geri getirir.

## Secret oluşturmak ve güncellemek

**Yeni secret** bir ad ve bir değer ister. Ad zaten varsa, silinmiş bir secret'a aitse ya da değerin başında veya
sonunda boşluk varsa uyarır.

Bir değeri değiştirmek için secret'ı açıp yeni değer girin; Key Vault eski değeri önceki versiyon olarak
saklar. Content type ve tag'ler siz değiştirmedikçe korunur.

## Toplu işlemler

Listede secret'ları işaretleyin (ya da **Listelenenlerin hepsini seç**) ve beliren çubukla bir seferde en fazla 500
tanesini kapatın, açın ya da silin. Sonuç hangilerinin başarılı olduğunu gösterir.

Silinen secret'lar **Silinenler** sekmesine düşer. Oradan **Geri yükle** ile geri alabilir ya da vault'ta purge
koruması yoksa **Kalıcı sil** ile kalıcı olarak silebilirsiniz. Purge geri alınamaz.

## Kubernetes

Cluster'ınız secret'ları [External Secrets Operator](https://external-secrets.io) ile Key Vault'tan okuyorsa bir secret'ı
açıp **Cluster'da bul**'a basın. kvm onu okuyan ExternalSecret'ları, yazdıkları Kubernetes secret'ını ve durumlarını gösterir.
**Force-sync** yenileme aralığını beklemeden hemen sync eder; uygulamanızın yine de yeniden başlaması gerekebilir.

kvm bir cluster'a yalnızca düğmeye bastığınızda bağlanır. Vault'u birden fazla cluster okuyorsa hangisine bakacağını bir
kez sorar; **Başka bir cluster'a bak** bunu değiştirir. kubectl yoksa bu bölüm görünmez.

**Ayarlar > Kubernetes** hangi vault'u hangi cluster'ın okuduğunu listeler. **Cluster'ları bul** bunu kubeconfig'inizdeki
bütün context'lerde arar. Listeye bakın, birden fazla cluster varsa birini seçin ve **Kaydet**'e basın; kaydetmeden hiçbir
şey yazılmaz. Ayarlarınızda zaten yazılı olan cluster değişmez; vault başka bir yerde bulunduysa liste bunu söyler. kvm yeni
bir seçimi, cluster'ın o vault'u okuduğunu görmeden kaydetmez.

- kvm `ClusterSecretStore` ve `SecretStore` arar. `SecretStore` yalnızca kendi namespace'ine hizmet eder; bu yüzden yalnızca
  oradaki, o store'u kullanan ExternalSecret'lar gösterilir. Başka bir vault'tan okunan aynı adlı secret gösterilmez.
  Ayarlarınızdaki cluster'da store bulunamazsa kvm yalnızca secret'ın adına bakar.
- Ulaşılamayan cluster'lar adıyla söylenir; VPN kapalı olabilir. Store'ları listeleme yetkinizin eksik olduğu cluster'lar da
  ayrıca söylenir. Bulunanlar yine kullanılır.
- Yalnızca `kubectl get` çalışır, sizin yetkinizle: `clustersecretstores`, `secretstores` ve `externalsecrets` için `list`.
  Yalnızca **Force-sync** bir şey değiştirir.

## Uygulamalar ve ortamlar

Secret adlarınız `shop-test--api--ConnectionStrings--Default` gibiyse Ayarlar'dan **Uygulama ve ortam görünümünü** açın. kvm
adları şöyle okur:

```text
<app>-<env>--common--<key>      uygulamanın bütün servisleri için ortak
<app>-<env>--<service>--<key>   tek bir servis; ortak değerin yerine geçer
```

Uymayan adların sıradan filtre düğmeleri kalır. Her uygulama ve ortam için bir düğme, servis için bir sütun ve hangi değerin hangisinin yerine geçtiği bilgisi gelir.
**Yeni secret** adı parçalarından kurar ve onu birkaç ortamda aynı anda, her birinde ayrı değerle oluşturabilir. Geri
okuyamayacağı bir adı kabul etmez. Başka adlar için formun üstünde **Ortam ve scope dışına ekle** vardır.

Birden fazla ortam ve karşılaştırma için her ortamın hangi vault'u kullandığını aynı sayfada belirtin.

### Ortamları karşılaştırmak

**Ortamları karşılaştır** "test'te olup prod'da eksik olan ne?" sorusunu cevaplar. Bir uygulama ve bir *base*
ortam seçin. kvm base ortamın her secret'ını alır, scope'unu ve key'ini diğer ortamların
vault'larında arar. Her hücre secret'ın orada olup olmadığını, kapalı mı eksik mi olduğunu
gösterir. Yalnızca adlar karşılaştırılır, değerler asla okunmaz.

- **Scope'a göre** tabloyu tek bir servise daraltır.
- **Yalnızca eksik / devre dışı olanlar** her yerde sorunsuz olan satırları gizler.
- Başka ortamlarda olup base ortamda olmayan secret'lar ayrıca listelenir.
- **Markdown olarak kopyala** tabloyu kopyalar; bir ticket ya da review için kullanışlıdır.

Karşılaştırmanın her ortamın vault'unu bilmesi gerekir; Ayarlar bunun için var.

### Kendi adlarınız

Bir uygulamanın adları farklıysa Ayarlar'da o uygulamanın yanındaki **Düzenle…** bağlantısına basın. kvm açık
vault'tan bir ad alır ve her parçasının ne olduğunu sorar: uygulama, ortam, servis ya da anahtar. Başka bir ad seçebilir ya
da yazabilirsiniz. Altında, kvm'nin o vault'taki adları nasıl okuyacağını görürsünüz.

Ortam ve servis olmayabilir, `shop--Key` adındaki gibi. Adlarda ortam yoksa kvm onu vault'tan anlar; bu yüzden bir
uygulamanın iki ortamı aynı vault'u kullanamaz. Seçim belirsizse kvm nedenini söyler ve kaydetmez.

Her uygulamanın kendi adlandırma kuralı olabilir: kuralı **yalnızca** o uygulamaya ya da bütün uygulamalara uygulayın.
Adlarını henüz okuyamadığı bir uygulama eklediğinizde kvm kuralı kendiliğinden sorar. Cevaplayana kadar, adı uygulamanın adıyla başlayan secret'lar için bir filtre
düğmesi çıkar.

kvm cevabı `palamar.yaml` (ya da `kvm.yaml`) dosyasının `naming:` bölümünde saklar; bunu elle de yazabilirsiniz:

```yaml
naming:
  template: "{app}-{env}--{scope}--{key}"
  regex: ""
  apps:                          # adları farklı kurulan uygulamalar
    blog: "{app}--{scope}--{key}"
    crm: "{app}-{scope}-{key}"
  shared_scope: common
  groups: []                     # ör. [{prefix: platform, label: Infra}]
```

- **`template`** bir uygulamanın secret adlarının düzenidir. Yeni adlar her zaman buradan üretilir. `{app}` ve
  `{key}` zorunludur, `{env}` ve `{scope}` (servis) isteğe bağlıdır; her biri bir kez geçer, aralarında en az bir tire olur, örneğin
  `{env}-{app}--{scope}--{key}`. Uygulama ya da ortam adında tek tire (`my-shop`) yalnızca yanında `--`
  dışında bir şey yoksa kullanılabilir, `{app}--{env}--{scope}--{key}` düzenindeki gibi.
- **`regex`** şablonun tek başına okuyamadığı adlar içindir. Şablonun her parçası için aynı adlı bir grup
  gerekir, adın tamamıyla eşleşmelidir ve [Go'nun yazımını](https://pkg.go.dev/regexp/syntax) kullanır
  (lookahead yoktur). Yalnızca adların nasıl okunduğunu değiştirir:
  `(?P<app>shop|web)-(?P<env>test|prod)--(?P<scope>.+?)--(?P<key>.+)`.
- **`shared_scope`** değerleri uygulamanın bütün servislerine giden scope'tur.
- **`groups`** bir uygulamaya ait olmayan secret'ların ön ekleridir: her düzende `<ön ek>--<bileşen>--<yol>`.
  Etiket, filtrede görünen addır. Bu ayardan önce yazılmış dosyalarda Infra adlı `platform` grubu vardır; kvm bir sonraki
  kayıtta onu dosyaya yazar.

Kaydederken hepsi denetlenir: geri okunamayan bir şablon, uygulamalarınız ve ortamlarınız için şablonla
uyuşmayan bir regex, Key Vault'un 127 karakter sınırını aşan bir ad, iki kez yazılmış bir grup ya da bir
uygulamanın ön ekine benzeyen `shop-test` gibi bir grup kabul edilmez. Bölüm hatalıysa kvm
secret'lar yerine nedenini gösterir.

Adları alışılmış düzende kurulmayan bir ürün için pgp henüz Key Vault'a yazamaz; başka adlar kullanmak yerine bunu söyler.

## Ayar dosyası

Seçimleriniz `~/.config/palamar/palamar.yaml` varsa ona, yoksa yanındaki `kvm.yaml`'a kaydedilir. Dosyayı elle
düzenlemeniz gerekmez. Önceki sürüm `.bak` olarak saklanır.

```yaml
keyvault:                        # kvm.yaml'da bu anahtarlar en üst düzeydedir
  prod_vaults: [kv-shop-prod-01]
  non_prod_vaults: [kv-shop-test-01]
  prod_confirmation: true        # false: prod'daki değişiklikten önce sorulmaz
  show_filters: true
  filters:
    - {match: mail-, label: Mail sunucusu}   # mail- ile başlayan adlar
    - {match: "*url*"}                       # içinde url geçen adlar
    - {match: tmp-, hidden: true}
  use_naming: false              # uygulamalar ve ortamlar
  external_secrets: true         # Cluster'da bul
  kube_contexts: {kv-shop-prod-01: shop-prod}   # bakılacak cluster
```

Dosya okunamıyorsa her vault prod sayılır ve soru açıktır. `use_naming` ayarından önce yazılmış bir dosyada uygulamalar ve
ortamlar açıktır.

Önceki Python araçlarından kalan `~/.config/ops/config.yaml` varsa ve henüz bir ayar dosyası yoksa Ayarlar onu içe
aktarmayı önerir.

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
- **Ortamları karşılaştır düğmesi yok:** Ayarlar'dan [Uygulamalar ve ortamlar](#uygulamalar-ve-ortamlar)'ı açın.
- **Ortamları karşılaştır "Henüz uygulama tanımlanmadı" diyor:** uygulamayı Ayarlar'a ekleyin.
- **Oluşturma formu diğer ortamları sunmuyor:** seçtiğiniz app-env, Ayarlar'daki hiçbir uygulamanın
  eşlemesinde yok.
- **Bir vault'ta 403:** hesabınızın o vault'a veri erişimi yok (RBAC rolü ya da access policy).
