# ⚓️ Kube-Palamar

Türkçe | [English](README.md)

Günlük Kubernetes operasyonları için küçük, yerel web arayüzleri. Her araç tek bir binary'dir ve arayüzünü
`127.0.0.1` üzerinde sunar. Zaten kullandığınız CLI'ları ve oturumları (`helm`, `helmfile`, `kubectl`, `az`)
kullanır; agent, veritabanı ya da saklanan kimlik bilgisi yoktur.

*Palamar*, gemiyi iskeleye bağlayan halattır. Bu araçlar da cluster'larınızı sağlam bağlı tutar.

| Araç | Ne yapar | Gereksinim |
|------|----------|------------|
| **hfm**: Helmfile Manager | Bir helmfile'ın release'lerini ortamlar arasında gösterir. Release bazında veya toplu `diff` ve `apply` çalıştırır, logları canlı izletir. Canlı `helm list` durumunu ve drift'i gösterir. Yeni chart versiyonlarını kontrol eder (Helm repo ve OCI registry), values değişikliklerini önizler ve helmfile'daki versiyonu günceller. | `helmfile`, `helm` (`helm-diff` eklentisiyle), kube context'leri |
| **kvm**: Key Vault Manager | Azure Key Vault secret'larını ESO isim sözleşmesine göre listeler. Yeni versiyon oluşturur; enable, disable, sil, geri al ve purge işlemlerini (toplu da) yapar. Secret adlarını test/stage/prod arasında karşılaştırır. Bir secret'ı okuyan ExternalSecret'ları bulur ve force-sync yapar. | `az login`, isteğe bağlı `kubectl` |

Linux ve macOS desteklenir. Araçlar birbirinden bağımsızdır; yalnızca ihtiyacınız olanı kurun.

---

## 📦 Kurulum

### GitHub Releases'tan

[Releases](https://github.com/ruchany13/kube-palamar/releases) sayfasından işletim sisteminize ve
işlemcinize uygun arşivi indirin. Her arşivde binary, lisans, bu README ve örnek bir config bulunur.

```bash
# örnek: Apple silicon için hfm; linux_amd64, linux_arm64, darwin_amd64 veya darwin_arm64 seçin
VERSION=0.1.0
curl -LO "https://github.com/ruchany13/kube-palamar/releases/download/v${VERSION}/hfm_${VERSION}_darwin_arm64.tar.gz"
tar -xzf "hfm_${VERSION}_darwin_arm64.tar.gz"
sudo install "hfm_${VERSION}_darwin_arm64/hfm" /usr/local/bin/
```

Her release'teki `checksums.txt` SHA-256 özetlerini içerir (`shasum -a 256 -c checksums.txt --ignore-missing`).

macOS'ta tarayıcıyla indirilen binary karantinaya alınabilir. Bir kez
`xattr -d com.apple.quarantine /usr/local/bin/hfm` çalıştırın.

### Go ile (1.23+)

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
go install github.com/ruchany13/kube-palamar/cmd/kvm@latest
```

### Kaynaktan

```bash
git clone https://github.com/ruchany13/kube-palamar.git
cd kube-palamar
make build        # -> bin/hfm, bin/kvm
```

---

## 🚀 Kullanım

İki araç da aynı komutları kullanır:

```text
<araç> [serve]           ön planda çalıştır (varsayılan)
<araç> start [--open]    arka planda çalıştır
<araç> stop | restart | status
<araç> logs [-F]         arka plan logunu göster (veya takip et)
<araç> version
bayraklar: --port N, --open (tarayıcıyı aç)
```

### hfm

```bash
cd ~/src/infra/helmfile && hfm --open      # ./helmfile.yaml(.gotmpl) kullanılır
hfm -f ~/src/infra/helmfile/helmfile.yaml.gotmpl start --open
```

Arayüz http://127.0.0.1:8766 adresinde açılır. hfm açılışta her ortam için `helmfile build` çalıştırır,
ardından tüm release'leri arka planda `helmfile diff` ile tarar.

### kvm

```bash
az login
kvm start --open
```

Arayüz http://127.0.0.1:8765 adresinde açılır. Subscription ve vault'lar `az` oturumunuzdan bulunur.

---

## ⚙️ Yapılandırma

Config dosyaları isteğe bağlıdır ve `~/.config/palamar/<araç>.yaml` konumundadır. Klasör `$XDG_CONFIG_HOME`
veya `$PALAMAR_CONFIG_DIR` ile değiştirilebilir. Açıklamalı şablonlar:

- [examples/hfm.yaml](examples/hfm.yaml): helmfile yolu, port, paralellik, test ortamları
- [examples/kvm.yaml](examples/kvm.yaml): prod / non-prod vault'lar, vault başına kube context, ortam karşılaştırma uygulamaları

```bash
mkdir -p ~/.config/palamar
cp examples/hfm.yaml ~/.config/palamar/hfm.yaml
```

Ortam değişkenleri: `HFM_FILE`, `HFM_PORT`, `HFM_HOSTS`, `KVM_CONFIG`, `KVM_PORT`, `KVM_HOSTS`.
Arka plan logları ve pid dosyaları `~/.local/state/<araç>/` altındadır (`$XDG_STATE_HOME`).

### Prod güvenliği

- **hfm**: Helmfile values'unda `tier: test` olmayan ya da `test_envs:` listesinde yer almayan her ortam
  prod sayılır. Prod ortama apply için `PROD` yazarak onay vermek gerekir.
- **kvm**: Prod vault'a yazmak için vault adını yazmak gerekir. Bir vault şu durumlarda prod sayılır: adında
  `prod` geçiyorsa, içinde `<app>-prod--` secret'ları varsa veya adında `dev`/`test`/`tst` geçmiyorsa.
  `prod_vaults:` ve `non_prod_vaults:` bu tahmini geçersiz kılar.

---

## 🔒 Güvenlik notları

- Sunucular yalnızca `127.0.0.1` üzerinde dinler. Kabul edilen `Host` adları `127.0.0.1`, `localhost`,
  `*.internal` ve `hosts:` ile eklediklerinizdir.
- Her API çağrısı özel bir header ve aynı origin ister. Ziyaret ettiğiniz başka web sayfaları araçları
  kullanamaz (CSRF / DNS rebinding koruması). Yanıtlar `no-store`'dur ve frame içine alınamaz.
- Hiçbir şey diske yazılmaz. kvm secret *adlarını ve metadata'sını* bellekte tutar. Değerler yalnızca
  **Show value**'ya tıklayınca okunur ve 30 saniye sonra yeniden gizlenir.
- Araçlar sizin kimlik bilgilerinizle (kube context'leri, `az login`) çalışır; sizin yapabildiğiniz her
  şeyi yapabilirler.

---

## 🛠 Geliştirme

```bash
make test     # go test -race ./...
make lint     # go vet + gofmt kontrolü
make build    # bin/
make notes    # release notlarını önizle (git-cliff gerekir)
```

Dizinler: `cmd/<araç>` giriş noktalarını, `internal/<araç>` mantık ve API'yi, `internal/core` ortak CLI,
daemon, sunucu sıkılaştırma ve config kodunu, `web/` gömülü arayüzleri içerir.

### Branch'ler ve release

- Feature branch'te çalışın ve `dev`'e PR açın. Release için `dev`'i `main`'e merge edin.
- [Conventional Commits](https://www.conventionalcommits.org/) kullanın (`feat:`, `fix:`, `docs:` …). Release
  notları bunlardan [git-cliff](https://git-cliff.org/) ile üretilir.
- Release için `main`'i tag'leyip push edin:

  ```bash
  git checkout main && git pull
  git tag v0.1.0 && git push origin v0.1.0
  ```

  `release` workflow'u testleri çalıştırır, linux/darwin × amd64/arm64 arşivlerini derler ve git-cliff
  notlarıyla bir GitHub Release yayınlar. `main` üzerinde olmayan tag'ler reddedilir.

---

## 📄 Lisans

[MIT](LICENSE)

## 👨‍💻 Geliştirici

**Ruchan Yalçın**
- GitHub: [@ruchany13](https://github.com/ruchany13)
- Website: [www.ruchan.dev](https://www.ruchan.dev)
- Email: ruchany13@gmail.com
