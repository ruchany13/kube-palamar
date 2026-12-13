# ⚓️ Kube-Palamar

Türkçe | [English](README.md)

Palamar, gemiyi iskeleye bağlayan kalın halattır. Bu repo da benim için aynı işi gören küçük araçlardan
oluşuyor: komut satırında uğraştırıcı olan günlük Kubernetes işleri için terminalin yanında açık tuttuğum
sade web arayüzleri.

Her araç tek bir binary'dir. Kendi bilgisayarınızda (`127.0.0.1`) bir web sayfası açar ve işini zaten
kullandığınız CLI'lar ve oturumlarla yapar: `helmfile`, `helm`, `kubectl`, `az`. Cluster'a kurulacak bir
agent, bir veritabanı ya da saklanan bir kimlik bilgisi yoktur. Komut satırında ne yapabiliyorsanız
arayüzde de tam olarak onu yapabilirsiniz.

Şu an iki araç var:

**hfm (Helmfile Manager).** Bir helmfile'ı gösterin, tüm ortamlardaki bütün release'leri tek sayfada
görün. `diff` ve `apply`'ı tek bir release için ya da birden fazlası için aynı anda çalıştırıp çıktıyı
canlı izleyebilirsiniz. Cluster'da gerçekte kurulu olanı (`helm list`) helmfile'ın istediğiyle yan yana
gösterir, böylece drift hemen göze çarpar. Helm repolarında ve OCI registry'lerinde yeni chart versiyonu
var mı diye bakar, iki versiyon arasında varsayılan values'un nasıl değiştiğini gösterir ve onay
verdiğinizde yeni versiyonu helmfile'ınıza yazar.

**kvm (Key Vault Manager).** External Secrets Operator isim kuralına uyan Azure Key Vault secret'ları
için daha rahat bir pencere. Arayıp filtreleyebilir; yeni versiyon oluşturabilir; enable, disable, silme,
geri alma ve purge işlemlerini tek tek ya da toplu yapabilir; hangi secret'ın test, stage ve prod'da
olduğunu karşılaştırabilirsiniz. Bir secret'ı okuyan ExternalSecret'ları bulup senkronize olmaya da
zorlayabilir.

İkisi de macOS ve Linux'ta çalışır. Birbirine bağlı değiller; yalnızca ihtiyacınız olanı kurun.

## Kurulum

En kolay yol [Releases](https://github.com/ruchany13/kube-palamar/releases) sayfasından hazır derlemeyi
almak. Her araç için Linux ve macOS'a, Intel/AMD ve ARM işlemcilere uygun birer arşiv bulunur. Her
arşivde binary, bu README ve örnek bir config dosyası vardır. Aşağıdaki komutlar en son sürümü ve
makinenize uygun arşivi kendisi seçer.

**hfm:**

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/hfm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "hfm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "hfm_${VERSION}_${OS}_${ARCH}/hfm" /usr/local/bin/
hfm version
```

**kvm** için de aynısı, `hfm` yerine `kvm` ile:

```bash
VERSION=$(curl -fsSL https://api.github.com/repos/ruchany13/kube-palamar/releases/latest | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
OS=$(uname -s | tr '[:upper:]' '[:lower:]'); ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
curl -fLO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
tar -xzf "kvm_${VERSION}_${OS}_${ARCH}.tar.gz"
sudo install "kvm_${VERSION}_${OS}_${ARCH}/kvm" /usr/local/bin/
kvm version
```

Komutları `~/Downloads` gibi geçici bir klasörde çalıştırın; arşivi ve açılan klasörü sonra
silebilirsiniz. Güncellemek için de aynı komutlar yeterli. Araç servis olarak çalışıyorsa ardından
`hfm service restart` (ya da `kvm service restart`) çalıştırın.

İndirdiğiniz dosyayı doğrulamak isterseniz her release'te bir `checksums.txt` da var
(`shasum -a 256 -c checksums.txt --ignore-missing`). `curl` yerine tarayıcıyla indirirseniz macOS dosyayı
karantinaya alabilir; bir kez `xattr -d com.apple.quarantine /usr/local/bin/hfm` çalıştırmak yeterli.

`hfm version` bilinmeyen komut hatası veriyorsa `PATH`'inizde aynı adlı eski bir kurulum önce
bulunuyordur. `type -a hfm` hangisinin çalıştığını gösterir; eskisini kaldırın.

Go 1.23 veya daha yenisi kuruluysa `go install` da olur:

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
```

Kaynaktan derlemek için `make build` yeterli; binary'ler `bin/` klasörüne çıkar.

## İlk çalıştırma

hfm için `helmfile`, `helm` ve `helm-diff` eklentisi gerekir. Helmfile'ınızın olduğu klasöre gidip
başlatın:

```bash
cd ~/src/infra/helmfile
hfm --open
```

Sayfa http://127.0.0.1:8766 adresinde açılır. hfm önce her ortamı render eder, sonra arka planda bütün
release'ler için `diff` çalıştırır; bu yüzden ilk sonuçlar birkaç dakika sürebilir.

kvm için Azure CLI ile giriş yapmış olmanız yeterli. `kubectl` isteğe bağlıdır, yalnızca ExternalSecret
özellikleri için kullanılır:

```bash
az login
kvm --open
```

http://127.0.0.1:8765 adresinde açılır, subscription ve vault'larınızı kendisi bulur. Bir uygulamanın
secret'larını ortamlar arasında karşılaştırmak ya da bir secret'ı hepsine birden eklemek için **⚙ Settings**
sayfasında hangi vault'un hangi ortama ait olduğunu tanımlayın.

Her aracın yaptığı her şeyi [hfm rehberi](docs/hfm_TR.md) ve [kvm rehberi](docs/kvm_TR.md) adım adım
anlatıyor.

## Sürekli açık tutmak

Hızlıca bakmak için bir terminalde çalıştırmak yeterli, ama terminal kapanınca araç da kapanır. Günlük
kullanım için servis olarak kurun. Böylece oturum açtığınızda kendiliğinden başlar, çökerse yeniden
başlar; size yalnızca bir yer imi kalır:

```bash
hfm service install -f ~/src/infra/helmfile/helmfile.yaml.gotmpl
kvm service install
```

Varsayılan olarak her zamanki port kullanılır (hfm 8766, kvm 8765). Başka bir port için `--port` verin:

```bash
hfm service install --port 9000
```

macOS'ta `~/Library/LaunchAgents` altında bir launchd agent'ı, Linux'ta `~/.config/systemd/user`
altında bir systemd kullanıcı servisi oluşturulur. Bilmekte fayda olan birkaç şey:

- Servis, kurulum anındaki `PATH`, `KUBECONFIG` ve aracın kendi `HFM_*`/`KVM_*` değişkenlerini hatırlar;
  çünkü launchd ve systemd programları neredeyse boş bir ortamla başlatır. İleride `helmfile` veya `az`'ı
  başka bir yere kurarsanız `service install`'u yeniden çalıştırmanız yeterli.
- Binary'yi güncelledikten sonra `hfm service restart` yeni sürümü devreye alır.
- `hfm service status` çalışıp çalışmadığını söyler, `hfm logs -F` logunu takip eder.
- `hfm service uninstall` servisi durdurup kaldırır.
- Masaüstü oturumu olmayan bir Linux sunucuda, kullanıcı servislerinin oturum açık değilken de çalışması
  için bir kez `loginctl enable-linger $USER` çalıştırın.

Sadece bir sonraki yeniden başlatmaya kadar arka planda çalışsın istiyorsanız `hfm start` / `hfm stop`
hâlâ işinizi görür.

Bütün komutlar bir arada:

```text
hfm [serve]                    ön planda çalıştır (varsayılan)
hfm start | stop | restart     yeniden başlatmaya kadar arka planda çalıştır
hfm status | logs [-F]         durumu gör, logu oku
hfm service install [--port N] oturum açılınca servis olarak çalıştır
hfm service uninstall | restart | status
hfm version
```

kvm'de de aynı komutlar var. `--open` başlattıktan sonra tarayıcıyı açar.

## Yapılandırma

Hiçbir şeyi ayarlamak zorunda değilsiniz. Varsayılanları değiştirmek isterseniz `~/.config/palamar/`
altına bir config dosyası koyun (`$XDG_CONFIG_HOME` ve `$PALAMAR_CONFIG_DIR` de dikkate alınır).
[examples](examples) klasöründe başlangıç için açıklamalı şablonlar var:

```bash
mkdir -p ~/.config/palamar
cp examples/hfm.yaml ~/.config/palamar/hfm.yaml
```

hfm'de en işe yarayan ayar `file:`: helmfile'ınızın yolunu yazarsanız aracı her yerden başlatabilirsiniz.
kvm'nin kendi dosyası için bir **Settings** sayfası var, bu yüzden dosyayı elle düzenlemeniz nadiren
gerekir. Orada her uygulamanın ortamlarını vault'larıyla eşlersiniz (`apps:`), hangi vault'ların prod
sayılacağını ve bir vault'u hangi cluster'ın okuduğunu belirlersiniz. Kaydederken önceki dosya
`kvm.yaml.bak` olarak saklanır. Eski Python araçlarını kullandıysanız sayfa, ayarlarını
`~/.config/ops/config.yaml`'dan içe aktarmayı önerir. kvm dosyasını her değişiklikte yeniden okur,
yeniden başlatmaya gerek yoktur.

Aynı işi gören birkaç ortam değişkeni de var: `HFM_FILE`, `HFM_PORT`, `HFM_HOSTS`, `KVM_CONFIG`,
`KVM_PORT` ve `KVM_HOSTS`. Loglar ve pid dosyaları `~/.local/state/<araç>/` altında tutulur.

### hfm hangi cluster'a bağlanır?

Tam olarak helmfile'ın kullanacağına: release'in `kubeContext`'ine ya da `helmDefaults.kubeContext`'e.
Helmfile'ınızda ikisi de yoksa her ortam o an aktif olan kube context'e gider. Birden fazla cluster
yönetiyorsanız bu nadiren istenen şeydir. Bilinen çözüm, her release'e context'i bir ortam değerinden
alan tek bir satır eklemek:

```yaml
environments:
  prod:
    values:
      - cluster: prod-cluster

releases:
  - name: my-app
    kubeContext: "{{ .Values.cluster }}"
```

### Prod için emniyet kemerleri

İki araç da aksi söylenmedikçe her şeyi prod sayar ve önce bir onay yazmanızı ister.

hfm'de bir ortam, values'unda `tier: test` yoksa ya da config'te `test_envs:` altında listelenmemişse prod
sayılır. Prod'a apply için `PROD` yazmanız gerekir.

kvm'de prod bir vault'a yazmak için vault adını yazmanız gerekir. Bir vault şu durumlarda prod sayılır:
adında `prod` geçiyorsa, içinde `<app>-prod--` secret'ları varsa ya da adında `dev`, `test` veya `tst`
geçmiyorsa. Config'teki `prod_vaults:` ve `non_prod_vaults:` her türlü şüpheyi ortadan kaldırır.

## Güvenlik

Araçlar, aynı zamanda internette gezindiğiniz bir dizüstünde güvenle çalışacak şekilde tasarlandı:

- Yalnızca `127.0.0.1` üzerinde dinlerler. Kabul edilen host adları `127.0.0.1`, `localhost`,
  `*.internal` ve `hosts:` ile eklediklerinizdir.
- Her API çağrısı özel bir header ister ve sayfanın kendisinden gelmek zorundadır; böylece açık olan başka
  bir web sitesi araçlara istek gönderemez (CSRF ve DNS rebinding'e karşı koruma). Yanıtlar asla
  önbelleğe alınmaz ve sayfa bir frame içine gömülemez.
- Hiçbir secret diske yazılmaz. kvm secret'ların yalnızca *adlarını ve metadata'sını* bellekte tutar; bir
  değer ancak **Show value**'ya tıkladığınızda okunur ve 30 saniye sonra yeniden gizlenir.
- Araçlar sizin kimlik bilgilerinizle çalışır, yani sizin yapabildiğiniz her şeyi yapabilirler. Onlara
  terminalinize davrandığınız gibi davranın.

## Geliştirme

```bash
make test     # go test -race ./...
make lint     # go vet ve gofmt kontrolü
make build    # binary'ler bin/ altında
make notes    # release notlarını önizle (git-cliff gerekir)
```

Kod düzeni sade: `cmd/<araç>` giriş noktalarını, `internal/<araç>` mantığı ve API'yi, `internal/core`
bütün araçların paylaştığı kısımları (komut satırı, arka plan servisi, sıkılaştırılmış HTTP sunucusu,
config), `web/` ise gömülü sayfaları içerir. Yeni bir araç `internal/core/cli`'ı kullanarak `serve`,
`start`, `service` ve diğer komutları hazır olarak kazanır.

Çalışmalar feature branch'lerinde yapılıp `dev`'e merge edilir; release için `dev` `main`'e merge edilir.
Commit mesajları [Conventional Commits](https://www.conventionalcommits.org/) kuralına uyar (`feat:`,
`fix:`, `docs:` …), çünkü release notları bunlardan [git-cliff](https://git-cliff.org/) ile üretilir.

Release yayınlamak için `main`'i tag'leyip tag'i push edin:

```bash
git checkout main && git pull
git tag v0.2.0 && git push origin v0.2.0
```

Ardından GitHub Actions testleri çalıştırır, Linux ve macOS arşivlerini derler ve release'i notlarıyla
birlikte yayınlar. `main` üzerinde olmayan bir tag reddedilir.

## Lisans

[MIT](LICENSE)

## Geliştirici

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
