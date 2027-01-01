# ⚓️ Kube-Palamar

Türkçe | [English](README.md)

Palamar, gemiyi iskeleye bağlayan kalın halattır. Bu repo da benim için aynı işi gören küçük araçlardan
oluşuyor: komut satırında uğraştırıcı olan günlük Kubernetes işleri için terminalin yanında açık tuttuğum
sade web arayüzleri.

Her araç kendi bilgisayarınızda (`127.0.0.1`) bir web sayfası açar ve işini zaten kullandığınız CLI'lar ve
oturumlarla yapar: `helmfile`, `helm`, `kubectl`, `az`. Cluster'a kurulacak bir agent yoktur.
Araçlar mevcut erişiminizi kullanır; pgp isteğe bağlı olarak admin parolasını bu bilgisayara kaydedebilir.

Dört araç var, **palamar** da hepsini birlikte çalıştırıyor:

**hfm (Helmfile Manager).** Bir helmfile'ı gösterin, tüm ortamlardaki bütün release'leri tek sayfada
görün. `diff` ve `apply`'ı tek bir release için ya da birden fazlası için aynı anda çalıştırıp çıktıyı
canlı izleyin. Cluster'da gerçekte kurulu olanı helmfile'ın istediğiyle yan yana gösterir, böylece drift
hemen göze çarpar. Yeni chart versiyonlarını bulur ve onay verdiğinizde helmfile'ınıza yazar.

**kvm (Key Vault Manager).** Azure Key Vault için daha rahat bir arayüz: açın, bir vault seçin, secret'larınızı tek tek ya
da toplu olarak arayın, okuyun, düzenleyin. Secret adlarınızdan filtreler çıkarır, prod bir vault'u değiştirmeden önce sorar
ve ortamları karşılaştırabilir. External Secrets Operator kullanıyorsanız bir secret'ı okuyan ExternalSecret'ları bulup
hemen sync eder.

**pgp (PG Provision Manager)** (isteğe bağlı, çok servisli ekipler için). Birden çok ürün ve sunucu üzerinde her servisin (hücre ya da
tenant'lara bölünmüş servislerde her instance'ın) PostgreSQL rolünü ve veritabanını, sunucu başına izleme
ya da CDC rolleriyle birlikte doğru yetkilerle oluşturur, bağlantı cümlelerini hazırlar. Azure Key Vault açıkken
admin parolasını vault'tan okur ve bağlantı cümlelerini oraya yazar; kapalıyken hiç Azure gerektirmez ve
yeni bağlantı cümlelerini sayfada bir kez gösterir.

**bgm (Budget Manager).** Azure aboneliklerinizde ne olduğunu tek tek ya da birlikte gösterir: her kaynak türü
için (AKS, PostgreSQL, PVC, Redis…) tek satırda adedi ve son bir ila altı aydaki maliyeti. Türe tıklayınca kaynakları
açılır. Neye harcandığını ve neyin değiştiğini anlatan raporu PDF ya da Excel olarak verir. Yalnızca okur.

**palamar** hepsini tek bir portta, http://127.0.0.1:8760 adresinde toplar: bir giriş sayfası, araçlar
arasında geçiş için bir üst çubuk (Alt+1 – Alt+4) ve tek bir ayar dosyası. Ürünlerinizi ve
ortamlarınızı vault, kube context, namespace ve PostgreSQL sunucusuyla bir kez tanımlarsınız, her araç
bunu kullanır.

Hepsi macOS, Linux ve Windows'ta çalışır.

## Gereksinimler

palamar tek bir binary'dir, yanında başka bir şey kurmanız gerekmez. Araçlar ise işlerini `PATH`'inizde
olması gereken komutlarla yapar; yalnızca kullandığınız araçların komutlarını kurmanız yeterli:

| Araç | Gerekli | İsteğe bağlı |
|---|---|---|
| **hfm** | `helmfile`, `helm`, `helm-diff` eklentisi, cluster'larınızı içeren bir kubeconfig | `kubectl`: cevap vermeyen cluster'ları zaman aşımını beklemeden atlar. `crds.yaml`'daki CRD'ler için gereklidir |
| **kvm** | Azure CLI (`az`) ve `az login` | `kubectl`: ExternalSecret'ları bulur ve senkronlar |
| **pgp** | PostgreSQL sunucularınıza (16 veya daha yenisi) ağ erişimi | Azure CLI ve `az login`: yalnızca Key Vault açıksa |
| **bgm** | Azure CLI (`az`) ve `az login`; Reader ve Cost Management Reader rolleri | `kubectl`: etiketi olmayan diskin PVC adını bulur |

```powershell
# Windows (PowerShell)
winget install Helm.Helm
winget install Kubernetes.kubectl
winget install Microsoft.AzureCLI
winget install Git.Git          # diff komutu için, aşağıya bakın
scoop install helmfile          # https://scoop.sh
```

```bash
# macOS (Homebrew)
brew install helm helmfile kubernetes-cli
brew install --cask azure-cli
```

Linux'ta resmi sayfaları izleyin: [helm](https://helm.sh/docs/intro/install/),
[helmfile](https://github.com/helmfile/helmfile#installation),
[kubectl](https://kubernetes.io/docs/tasks/tools/),
[Azure CLI](https://learn.microsoft.com/cli/azure/install-azure-cli-linux).

hfm için ardından [helm-diff](https://github.com/databus23/helm-diff#install) eklentisini kurun:

```bash
helm plugin install https://github.com/databus23/helm-diff --verify=false
```

Helm 4, git adresinden eklenti kurarken `--verify=false` ister; bu seçenek imza kontrolünü atlar. İmzası
doğrulanmış kurulum helm-diff sayfasında anlatılıyor. Helm 3 bu seçeneği tanımaz, orada yazmayın.

Windows'ta CRD karşılaştırması ayrıca bir `diff` komutu ister. Git for Windows ile gelir;
`C:\Program Files\Git\usr\bin` klasörünü `PATH`'inize ekleyin.

Yeni bir terminal açıp kurduklarınızı kontrol edin:

```bash
helmfile --version
helm version
helm plugin list      # diff listelenmeli
kubectl version --client
az version
```

palamar'ın kurulum ekranı da aynısını bir bakışta gösterir. palamar çalışırken yeni bir komut kurarsanız
yeni bir terminal açıp `palamar restart` çalıştırın; servis olarak çalışıyorsa `palamar service install`'u
yeniden çalıştırın.

## Kurulum

[Releases](https://github.com/ruchany13/kube-palamar/releases) sayfasından hazır derlemeyi alın. Linux,
macOS ve Windows'a, Intel/AMD ve ARM'a uygun birer palamar arşivi var; her birinde binary, İngilizce README,
`palamar.yaml` ve araçların İngilizce rehberleri bulunur. macOS ve Linux'ta aşağıdaki komutlar en son sürümü ve makinenize uygun arşivi
kendisi seçer:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/palamar_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "palamar_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "palamar_${VERSION}_${OS}_${ARCH}/palamar" /usr/local/bin/
palamar version
```

Komutları `~/Downloads` gibi geçici bir klasörde çalıştırın; arşivi ve açılan klasörü sonra
silebilirsiniz. Güncellemek için aynı komutlar, ardından `palamar service restart` yeterli.

Windows'ta şunu PowerShell'de çalıştırın, ardından `palamar`'ı bulması için yeni bir terminal açın.
Güncellemeden önce `palamar stop` çalıştırın, çünkü Windows çalışan bir programın üzerine yazmaz:

```powershell
$Version = (Invoke-RestMethod https://api.github.com/repos/ruchany13/kube-palamar/releases/latest).tag_name.TrimStart('v')
$Arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$Name = "palamar_${Version}_windows_${Arch}"
Invoke-WebRequest "https://github.com/ruchany13/kube-palamar/releases/download/v$Version/$Name.zip" -OutFile "$Name.zip"
Expand-Archive "$Name.zip" -DestinationPath .
$Bin = "$env:LOCALAPPDATA\Programs\palamar"
New-Item -ItemType Directory -Force $Bin | Out-Null
Copy-Item "$Name\palamar.exe" $Bin -Force
$UserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($UserPath -notlike "*$Bin*") { [Environment]::SetEnvironmentVariable('Path', "$UserPath;$Bin", 'User') }
```

`palamar` binary'si dört aracı da içerir; ilk çalıştırmadaki kurulum ekranından kullandıklarınızı
seçersiniz. Release'lerde yalnızca palamar var. Bir aracı tek başına çalıştırmak isterseniz, rehberinde
anlatıldığı gibi Go ile derleyin: [hfm](docs/hfm_TR.md), [kvm](docs/kvm_TR.md), [pgp](docs/pgp_TR.md), [bgm](docs/bgm_TR.md).

Takılabileceğiniz birkaç nokta:

- İndirmeyi doğrulamak için aynı release'teki `checksums.txt` dosyasını da aynı klasöre indirin ve
  `shasum -a 256 -c checksums.txt --ignore-missing` çalıştırın.
- `curl` yerine tarayıcıyla indirirseniz macOS dosyayı karantinaya alabilir; bir kez
  `xattr -d com.apple.quarantine /usr/local/bin/palamar` çalıştırmak yeterli.
- Windows derlemesi imzalı değil; tarayıcıyla indirilen dosya için SmartScreen uyarı verebilir.
  **Ek bilgi → Yine de çalıştır** ile başlatabilirsiniz.
- `palamar version` hata veriyorsa `PATH`'inizde aynı adlı eski bir kurulum önce bulunuyordur.
  `type -a palamar` hangisinin çalıştığını gösterir.

Go 1.26 veya daha yenisi kuruluysa `go install github.com/ruchany13/kube-palamar/cmd/palamar@latest` da
olur; `make build` ise her şeyi kaynaktan `bin/` altına derler.

## İlk çalıştırma

palamar'ı başlatıp sayfayı açın:

```bash
palamar --open
```

İlk çalıştırmada sayfa **Set up palamar** ekranıyla açılır. Kullandığınız araçları işaretleyin.
palamar her birinin yanında, çalıştırdığı komutların (`helmfile`, `az` …) `PATH`'te olup olmadığını
gösterir. Ardından ayarların neyle başlayacağını seçin: daha önce kullandıysanız araçların kendi
dosyaları, eski ops config'i ya da hiçbir şey. Kurulum `~/.config/palamar/palamar.yaml` dosyasını yazar ve
palamar yalnızca seçtiğiniz araçları gösterir. Araçları sonradan **Shared settings** sayfasındaki
**Tools** bölümünden, yeniden başlatmadan açıp kapatabilirsiniz. **Skip for now** bütün araçları açık ve
kendi dosyalarıyla bırakır.

http://127.0.0.1:8760 adresindeki giriş sayfasında her araç için bir kart var. Araçlar arka planda
başlar, sayfa hemen açılır; hfm biraz daha uzun sürer çünkü önce helmfile'ınızın her ortamını render
eder. hfm helmfile'ınızın yerini bilmiyorsa size sorar. Başlayamayan bir araç (`az` olmadan kvm gibi) nedenini kartında gösterir; sorunu
düzelttikten sonra **Retry**, palamar'ı yeniden başlatmadan tekrar dener.

Eksik bir komut varsa [Gereksinimler](#gereksinimler) bölümüne bakın.

Sonra bir aracı açın. Her araç ihtiyacı olanı sorar ve kendi **Settings** düğmesi vardır. Araçların her birini
rehberleri adım adım anlatıyor: [hfm](docs/hfm_TR.md), [kvm](docs/kvm_TR.md), [pgp](docs/pgp_TR.md), [bgm](docs/bgm_TR.md).

## Sürekli açık tutmak

Hızlıca bakmak için terminal yeterli, ama terminal kapanınca palamar da kapanır. Günlük kullanım için
servis olarak kurun. Böylece oturum açtığınızda kendiliğinden başlar, çökerse yeniden başlar; size
yalnızca bir yer imi kalır:

```bash
palamar service install --open
```

8760 dışında bir port için `--port` verin. macOS'ta `~/Library/LaunchAgents` altında bir launchd agent'ı,
Linux'ta `~/.config/systemd/user` altında bir systemd kullanıcı servisi oluşturulur.

- Servis, kurulum anındaki `PATH`, `KUBECONFIG` ve `PALAMAR_*`, `HFM_*`, `KVM_*`, `PGP_*`, `BGM_*` değişkenlerini
  hatırlar; çünkü launchd ve systemd programları neredeyse boş bir ortamla başlatır. İleride `helmfile`
  veya `az`'ı başka bir yere kurarsanız `palamar service install`'u yeniden çalıştırın.
- `palamar service status` çalışıp çalışmadığını söyler, `palamar logs -F` logunu takip eder,
  `palamar service uninstall` servisi kaldırır.
- Windows'ta `palamar service` henüz yok. `palamar start`, terminal kapansa da oturumu kapatana kadar
  çalışır. Oturum açılışında başlaması için Win+R ile `shell:startup` klasörünü açıp içine
  `palamar.exe start` komutuna bir kısayol koyun.
- Masaüstü oturumu olmayan bir Linux sunucuda, kullanıcı servislerinin oturum açık değilken de çalışması
  için bir kez `loginctl enable-linger $USER` çalıştırın.

Bütün komutlar bir arada (her araçta aynıları var):

```text
palamar [serve]                    ön planda çalıştır (varsayılan)
palamar start | stop | restart     yeniden başlatmaya kadar arka planda çalıştır
palamar status | logs [-F]         durumu gör, logu oku
palamar service install [--port N] oturum açılınca servis olarak çalıştır
palamar service uninstall | restart | status
palamar mcp                        yapay zekâ asistanı için salt okunur MCP sunucusu (yalnızca palamar)
palamar version
```

## Ortak ayarlar

palamar tek bir ayar dosyası tutar: `~/.config/palamar/palamar.yaml` (`$PALAMAR_CONFIG` başka bir yolu
gösterebilir; `$PALAMAR_CONFIG_DIR` veya `$XDG_CONFIG_HOME` varsayılan klasörü değiştirebilir).
Ürünlerinizi ve ortamlarını bir kez tanımlar:

```yaml
products:
  shop:
    environments:
      test:
        vault: kv-shop-test-01
        kube_context: shop-test
        namespace: shop-test
        postgres: shop-test     # pgp.servers altındaki bir sunucu
      prod:
        vault: kv-shop-prod-01
        kube_context: shop-prod
        prod: true
helmfile:
  file: ~/src/infra/helmfile/helmfile.yaml.gotmpl
pgp:
  servers:
    shop-test: {admin_host: pg-shop-test.example.internal, app_host: shop-test-pooler.db.svc.cluster.local, app_port: 5432}
```

Bir ortam için girdiğiniz vault, kvm'nin karşılaştırıp yazdığı ve pgp'nin bağlantı cümlelerini
sakladığı yerdir. `prod: true` ikisinin de yazmadan önce onay istemesini sağlar. Dosyayı elle
düzenlemeniz nadiren gerekir, çünkü her araç kendi bölümünü **Settings** altında düzenler: hfm helmfile'ı, kvm
ürünleri, ortamlarını ve hangi vault'ların prod olduğunu, pgp de PostgreSQL sunucularını ve servis listesini.
**Shared settings** sayfasında hepsine ait olanlar durur: dil, hangi araçların açık olduğu ve dosyanın yeri.
`kube_context`'i kvm ve bgm okur, dosyaya elle yazılır; `namespace` dosyada kalır ama kullanılmaz. Hepsi aynı dosyaya yazar, öncekini `palamar.yaml.bak` olarak saklar ve arada başka
biri dosyayı değiştirdiyse kaydetmeyi reddeder. kvm ve pgp değişikliği hemen görür, hfm ise **Reload**
ile.

Arayüz İngilizce ve Türkçedir. İngilizce açılır; **Shared settings** sayfasındaki **Language** bölümünden Türkçeyi
seçebilirsiniz. Seçim bütün araçlara birden uygulanır ve tarayıcıda hatırlanır. Loglar, komut satırı ve Azure, Helm ya
da kubectl'in kendi mesajları İngilizce kalır. Tek başına çalışan bir araçta seçim, aracın üst çubuğundadır. Bu
sayfadaki düğme adları İngilizce arayüzdekilerdir; araçların Türkçe rehberleri Türkçe adları kullanır.

`naming:` Key Vault secret'larının adı `<app>-<env>--<scope>--<key>` biçiminde olmayan ekipler içindir: adların
şablonunu, ortak scope'u ve altyapı secret'larının ön eklerini belirler. Yazılmazsa hiçbir şey değişmez;
[kvm rehberine](docs/kvm_TR.md#kendi-adlarınız) bakın.

`tools:` palamar'ın gösterdiği araçları listeler; yoksa hepsi açıktır. Yalnızca pgp, ayarı
varsa açık gelir; **Shared settings** sayfasındaki **Tools** bölümünden açabilirsiniz. Kapalı bir araç başlatılmaz,
giriş sayfasından ve üst çubuktan kalkar, ayarları ise dosyada kalır.

Dosya henüz yoksa kurulum ekranı onu elinizdekilerden oluşturmayı önerir: araçların kendi dosyaları
(`kvm.yaml`, `pgp.yaml`, `hfm.yaml`) ya da eski Python araçlarından kalan `~/.config/ops/config.yaml`.
Kaydet'e basana kadar hiçbir şey yazılmaz. Açıklamalı bir örnek:
[examples/palamar.yaml](examples/palamar.yaml) (release arşivinin kökünde `palamar.yaml` adındadır).

`palamar.yaml` yokken her araç `~/.config/palamar/` altındaki kendi dosyasını kullanmaya devam eder;
yani hfm, kvm ya da pgp'yi tek başına çalıştırmak eskisi gibi işler. Dosya oluşunca, tek başlarına
çalışırken de onu okurlar. Loglar ve pid dosyaları `~/.local/state/<araç>/` (veya
`$XDG_STATE_HOME/<araç>/`) altında tutulur.

## Yapay zekâ asistanı (MCP)

Bilgisayarınızdaki bir yapay zekâ asistanı palamar'a neyin drift'te olduğunu, bir diff'in neyi değiştireceğini veya
bir ortamda hangi secret'ların eksik olduğunu sorabilir. Salt okunurdur, vault'taki secret değerlerini görmez:

```bash
claude mcp add palamar -- palamar mcp
```

Diğer istemciler, araçlar, neyin korunup neyin korunmadığı [MCP rehberinde](docs/mcp_TR.md).

## Güvenlik

Araçlar, aynı zamanda internette gezindiğiniz bir dizüstünde güvenle çalışacak şekilde tasarlandı:

- Yalnızca `127.0.0.1` üzerinde dinlerler. Kabul edilen host adları `127.0.0.1`, `localhost`,
  `*.internal` ve `hosts:` ile eklediklerinizdir.
- API istekleri özel bir header ister ve farklı bir tarayıcı Origin'ini reddeder; bu, siteler arası
  isteklere karşı korumaya yardımcı olur. Host izin listesi DNS rebinding'i de sınırlar. Bunlar kimlik
  doğrulama değildir: diğer yerel süreçler API'yi çağırabilir. Yanıtlar önbelleğe alınmaz, sayfa frame'e
  gömülemez.
- Prod'a yazmadan önce bir onay yazmanız istenir.
- Ayarlarda secret değerleri değil, adlar ve adresler bulunur. kvm **Show value** ile bir değeri okur
  ve 30 saniye sonra gizler; pgp oluşturulan bağlantı cümlelerini yalnızca bellekte tutar. **Remember**
  seçilirse pgp admin parolasını işletim sistemi anahtarlığına veya şifreli bir dosyaya kaydeder;
  [pgp rehberine](docs/pgp_TR.md#kayıtlı-admin-parolaları) bakın. bgm kaynaklarınızın aylık maliyetini bu bilgisayarda
  tutar; [bgm rehberine](docs/bgm_TR.md#ne-saklanır) bakın.
- Araçlar sizin kimlik bilgilerinizle çalışır, yani sizin yapabildiğiniz her şeyi yapabilirler. Onlara
  terminalinize davrandığınız gibi davranın.

## Geliştirme

```bash
make test     # go test -race ./...
make lint     # go vet ve gofmt kontrolü
make e2e      # demo verisiyle tarayıcı testleri (Node.js gerekir)
make build    # binary'ler bin/ altında
make notes    # release notlarını önizle (git-cliff gerekir)
```

Sayfaları cluster veya Azure oturumu olmadan denemek için demo sunucusunu çalıştırın:

```bash
make demo                                  # http://127.0.0.1:8770
go run ./cmd/palamar-demo --dir ./tmp-demo # demo dosyalarını kendi dizininizde tutup düzenleyin
```

Demo, `internal/demo/data` içindeki uydurma helmfile, cluster, Key Vault ve maliyetlerle çalışan hfm, kvm ve bgm'dir.
`helmfile`, `helm`, `kubectl` veya `az` çalıştırmaz, bu yüzden gerçek bir cluster'a ya da vault'a erişemez.
Diff, apply, sürüm güncelleme ve secret değişiklikleri çalışır, sunucu durunca unutulur. Gösterilecek
durumları `cluster.yaml` (kurulu release'ler, chart sürümleri), `azure.yaml` (vault'lar, secret'lar) ve `budget.yaml` (kaynaklar, maliyetler)
belirler. `--dir` ile düzenlediğiniz dosyalar bir sonraki başlatmada okunur. `internal/demo/data` içine
gerçek isim veya değer koymayın. pgp demoda yoktur.

`cmd/<araç>` giriş noktalarını, `internal/<araç>` her aracın mantığını ve API'sini, `internal/palamar`
birleşik sunucuyu, `internal/core` bütün araçların paylaştığı kısımları (komut satırı, arka plan servisi,
sıkılaştırılmış HTTP sunucusu, ayar dosyaları, Key Vault istemcisi), `web/` ise gömülü sayfaları içerir.
Yeni bir araç `internal/core/cli`'ı kullanarak `serve`, `start`, `service` ve diğer komutları hazır olarak
kazanır. palamar'a eklemek için `cmd/palamar/main.go` içindeki araç listesine adı, başlığı, tek satırlık
açıklaması ve ihtiyaç duyduğu komutlarla bir kayıt eklemek yeterli. Giriş sayfası, üst çubuk, Alt+N,
kurulum ekranı ve Tools listesi bu listeden oluşur.
Sayfaların görünümü ve dili [DESIGN.md](DESIGN.md) dosyasında anlatılır; `go test ./web` buna uyulduğunu
denetler.

Çalışmalar feature branch'lerinde yapılıp `dev`'e merge edilir; release için `dev` `main`'e merge edilir.
Commit mesajları [Conventional Commits](https://www.conventionalcommits.org/) kuralına uyar (`feat:`,
`fix:`, `docs:` …), çünkü release notları bunlardan [git-cliff](https://git-cliff.org/) ile üretilir.

Release yayınlamak için `vX.Y.Z` yerine yeni bir sürüm yazın, `main`'i tag'leyip tag'i push edin:

```bash
git checkout main && git pull
git tag vX.Y.Z && git push origin vX.Y.Z
```

Ardından GitHub Actions testleri çalıştırır, Linux, macOS ve Windows için palamar arşivlerini derler ve release'i
notlarıyla birlikte yayınlar. Kararlı sürüm tag'leri `main` üzerinde olmalı; `dev` üzerindeki
`vX.Y.Z-dev.N` tag'leri ise en son sürüm olarak işaretlenmeyen ön sürümler yayınlar.

## Lisans

[MIT](LICENSE)

## Geliştirici

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
