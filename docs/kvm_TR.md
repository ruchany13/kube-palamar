# kvm: Key Vault Manager

Türkçe | [English](kvm.md)

kvm, Kubernetes'i [External Secrets Operator](https://external-secrets.io) ile Key Vault'tan besleyen
ekipler için Azure Key Vault'a açılan bir pencere. `az login` oturumunuzla çalışır; yani portalda
gördüğünüz subscription ve vault'ların aynısını görür. Bir secret'ın hangi uygulamaya, ortama ve servise
ait olduğunu söyleyen isim kuralını da anlar.

Bu rehber kvm ile neler yapabileceğinizi anlatıyor.

## Kurulum

kvm, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/kvm/ altında çalışır. Tek başına kurmak için arşivini
[Releases](https://github.com/ruchany13/kube-palamar/releases) sayfasından alın; bu komutlar makinenize
uygun en son sürümü seçer:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "kvm_${VERSION}_${OS}_${ARCH}/kvm" /usr/local/bin/
kvm version
```

Güncellemek için aynı komutlar yeterli; servis olarak çalışıyorsa ardından `kvm service restart`.
Go ile `go install github.com/ruchany13/kube-palamar/cmd/kvm@latest` da olur.

Tek başına kvm'de de palamar'daki komutlar var: `kvm [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` ve `version`. Portu 8765. Servis `PATH`,
`KUBECONFIG` ve `KVM_*` değişkenlerini hatırlar; ihtiyaç duyduğu bir CLI'ı taşıdıktan sonra
`kvm service install`'u yeniden çalıştırın.

## Başlamadan önce

Azure CLI ve bir oturum gerekir:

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

## İsim kuralı

kvm secret adlarından anlam çıkarır. Bir ad `--` ile ayrılmış üç parçadan oluşur:

```text
<app>-<env>--common--<config-path>      uygulamanın bütün servisleri için ortak
<app>-<env>--<service>--<config-path>   tek bir servis; ortak değeri ezer
platform--<component>--<secret-path>    altyapı, bir uygulamaya bağlı değil
```

Örneğin `shop-prod--common--ConnectionStrings--Default`, *prod*'daki *shop*'un bütün servisleri için
`ConnectionStrings:Default` ayarıdır; `shop-prod--api--ConnectionStrings--Default` ise bunu yalnızca *api*
servisi için ezer. Uygulama ve ortam adlarında yalnızca küçük harf ve rakam bulunur.

Kurala uymayan adlar da çalışır; kvm onları yalnızca "other" olarak gösterir.

## Bir vault'a göz atmak

Üstten bir subscription, soldan bir vault seçin. kvm yalnızca secret'ların *adlarını ve metadata'sını*
listeler; bir değer ancak siz istediğinizde okunur.

- Listenin üstündeki çipler app-env önekine göre süzer (`shop-test`, `shop-prod`, `platform`…).
- Arama kutusu adın bir kısmıyla eşleşir; düzenli ifade için **regex**'i işaretleyin.
- Durum filtresi açık ya da kapalı secret'ları gösterir.
- kvm listeyi bellekte tutar. Başka yerden (portal, CLI) yapılan değişiklikler **↻ Refresh**'ten sonra
  görünür.

Bir secret'a tıklayınca ayrıntıları açılır: çözümlenmiş ad, versiyonları, tag'leri ve content type'ı,
ezdiği ya da onu ezen secret'lar (common ve servis scope'u). **👁 Show value** güncel değeri okur ve 30
saniye sonra yeniden gizler.

## Secret oluşturmak ve güncellemek

**+ New secret** adı sizin için kuran bir form açar: app-env'i, bir scope'u (`common`, mevcut bir servis
ya da yenisi) ve config anahtarını seçin. Anahtarı uygulamanızın okuduğu şekilde yazabilirsiniz,
`ConnectionStrings:Default` ya da `ConnectionStrings__Default`; kvm onu `ConnectionStrings--Default`'a
çevirir. Önizleme son adı gösterir; aynı adda bir secret, silinmiş bir secret'ın adı ya da başında/sonunda
boşluk olan bir değer için uyarır. Kural dışındaki adlar için **Enter the full name**'e geçin.

**Birden fazla ortama aynı anda:** uygulama Settings'te eşlenmişse (aşağıya bakın) form uygulamanın
bütün ortamlarını listeler. İstediklerinizi işaretleyip her birine ayrı değer verin ya da **Same value in
all selected environments**'ı işaretleyin. kvm her ortam için, kendi vault'unda bir secret oluşturur.

Bir değeri değiştirmek için secret'ı açıp yeni değer girin; Key Vault eski değeri önceki versiyon olarak
saklar. Content type ve tag'ler siz değiştirmedikçe korunur.

## Toplu işlemler

Listede secret'ları işaretleyin (ya da **Select all listed**) ve beliren çubukla bir seferde en fazla 500
tanesini kapatın, açın ya da silin. Sonuç hangilerinin başarılı olduğunu gösterir.

Silinen secret'lar **Deleted** sekmesine düşer. Oradan **Recover** ile geri alabilir ya da vault'ta purge
koruması yoksa **Purge** ile kalıcı olarak silebilirsiniz. Purge geri alınamaz.

## Ortamları karşılaştırmak

**⇄ Compare envs** "test'te olup prod'da eksik olan ne?" sorusunu cevaplar. Bir uygulama ve bir *base*
ortam seçin. kvm base ortamın her secret'ını alır, `<app>-<env>--` önekini çıkarır ve kalanı diğer
ortamların vault'larında arar. Her hücre secret'ın orada olup olmadığını, kapalı mı eksik mi olduğunu
gösterir. Yalnızca adlar karşılaştırılır, değerler asla okunmaz.

- **Per scope** tabloyu tek bir servise daraltır.
- **Only missing / disabled** her yerde sorunsuz olan satırları gizler.
- Başka ortamlarda olup base ortamda olmayan secret'lar ayrıca listelenir.
- **Copy Markdown** tabloyu kopyalar; bir ticket ya da review için kullanışlıdır.

Karşılaştırmanın her ortamın vault'unu bilmesi gerekir; Settings bunun için var.

## Settings

**⚙ Settings**, `~/.config/palamar/kvm.yaml`'ı, ortak `palamar.yaml` varsa da onun kvm'ye ait kısmını
düzenler (sayfa hangisi olduğunu söyler). Kaydederken önceki dosya `.bak` olarak saklanır ve kvm
değişikliği hemen görür. Ortak dosyada bir uygulamanın ortamları ve vault'ları, palamar'ın **⚙ Shared
settings** sayfasının ve pgp'nin de gördüğü ürün ve ortamlardır; `prod: true` bir ortamın vault'u prod
sayılır.

**Apps.** Her uygulama için bir kart: adı (secret öneki) ve vault'larıyla birlikte ortamları,
karşılaştırma sütunlarında görmek istediğiniz sırayla. İki ortam aynı vault'u paylaşabilir, örneğin test
ve stage. Vault alanları mevcut subscription'daki vault'ları önerir, ama herhangi bir ad yazabilirsiniz.

```yaml
apps:
  shop:
    test: kv-shop-test-01
    stage: kv-shop-test-01
    prod: kv-shop-prod-01
```

**Production guard.** Prod bir vault'a yazmak (oluşturma, güncelleme, açma, kapatma, silme, geri alma,
purge) vault'un adını yazmanızı ister. kvm bir vault'un prod olup olmadığını tahmin eder: adında `prod`
geçiyorsa, içinde `<app>-prod--` secret'ları varsa ya da adında `dev`, `test` veya `tst` yoksa. Sayfadaki
iki liste şüpheyi ortadan kaldırır: *Always production* ve *Never production*.

**Kube contexts.** Bir vault'u okuyan ExternalSecret'ları bulmak için kvm'nin cluster'ı bilmesi gerekir.
Kayıt yoksa context'leriniz arasında vault'u gösteren bir ClusterSecretStore arar; buradaki bir kayıt bu
aramayı atlar.

**Eski ayarları içe aktarmak.** Eski Python araçlarından (ops-portal / opskit) kalan
`~/.config/ops/config.yaml` varsa sayfa onu içe aktarmayı önerir: product'lar uygulama olur, `prod: true`
ortamların vault'ları prod vault olur, tek bir context'ten okunan vault o context'i alır. Sonucu gözden
geçirip **Save**'e basana kadar hiçbir şey yazılmaz.

## ExternalSecret'lar ve force-sync

kvm bir secret'ın ayrıntılarından, cluster'larınızda onu okuyan ExternalSecret'ları durumları ve son
senkronizasyon zamanlarıyla gösterebilir. Bir değeri değiştirdikten sonra **force-sync**, bu
ExternalSecret'lardan yenileme aralıklarını beklemeden hemen tazelenmelerini ister; böylece pod'lar yeni
değere daha erken kavuşur. Uygulamanızın değeri yine de yeniden okuması gerekir, genelde bir restart ile.

## Güvenlik

- kvm yalnızca `127.0.0.1` üzerinde dinler ve yalnızca kendi sayfasından gelen istekleri kabul eder.
- Secret değerleri asla önbelleğe alınmaz ya da diske yazılmaz; gösterilen bir değer 30 saniye sonra
  gizlenir.
- kvm sizin Azure yetkilerinizle çalışır. Portalda okuyamadığınız bir vault burada da okunamaz.

## Sorun giderme

- **"Azure CLI (az) not found" ya da subscription yok:** Azure CLI'ı kurup `az login` çalıştırın. Servis
  olarak çalışırken kvm, `kvm service install` çalıştırdığınız andaki `PATH`'i kullanır; `az`'ı başka yere
  taşıdıysanız servisi yeniden kurun.
- **Compare envs "No apps are set up yet" diyor:** uygulamayı Settings'e ekleyin.
- **Oluşturma formu diğer ortamları sunmuyor:** seçtiğiniz app-env, Settings'teki hiçbir uygulamanın
  eşlemesinde yok.
- **Bir vault'ta 403:** hesabınızın o vault'a veri erişimi yok (RBAC rolü ya da access policy).
