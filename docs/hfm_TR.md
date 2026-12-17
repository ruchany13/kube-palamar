# hfm: Helmfile Manager

Türkçe | [English](hfm.md)

hfm, zaten var olan bir helmfile'ın üstüne bir web sayfası koyar. helmfile'ın yerini almaz: arayüzde
yaptığınız her işlem, sizin yazacağınız `helmfile` ve `helm` komutlarının aynısını kendi kube
context'lerinizle çalıştırır. Sayfa sizi selector yazmaktan, diff çıktısında kaybolmaktan ve neyin nerede
çalıştığını aklınızda tutmaktan kurtarır.

Bu rehber hfm ile sıradan bir günü anlatıyor.

## Kurulum

hfm, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/hfm/ altında çalışır.
Release'lerde yalnızca palamar var. hfm'yi tek başına çalıştırmak için Go 1.25 veya daha yenisiyle
derleyin:

```bash
go install github.com/ruchany13/kube-palamar/cmd/hfm@latest
hfm version
```

Güncellemek için aynı komut yeterli; servis olarak çalışıyorsa ardından `hfm service restart`.

Tek başına hfm'de de palamar'daki komutlar var: `hfm [serve]`, `start | stop | restart`, `status`,
`logs [-F]`, `service install | uninstall | restart | status` ve `version`. Portu 8766. Servis `PATH`,
`KUBECONFIG` ve `HFM_*` değişkenlerini hatırlar; ihtiyaç duyduğu bir CLI'ı taşıdıktan sonra
`hfm service install`'u yeniden çalıştırın.

## Başlamadan önce

`helmfile`, `helm` ve [helm-diff](https://github.com/databus23/helm-diff) eklentisi
(`helm plugin install https://github.com/databus23/helm-diff`) ile cluster'larınızın kube context'leri
gerekir.

hfm her release'i helmfile'ın kullanacağı cluster'a gönderir: release'in `kubeContext`'i, yoksa
`helmDefaults.kubeContext`. İkisi de yoksa release'ler o an aktif olan context'e gider. Birden fazla
cluster varsa her release'e bir context verin, genelde bir ortam değerinden:

```yaml
environments:
  shop-test:
    values:
      - cluster: shop-test   # kube context'in adı
        tier: test
  shop-prod:
    values:
      - cluster: shop-prod

releases:
  - name: api
    kubeContext: "{{ .Values.cluster }}"
```

`tier: test` bir ortamı test ortamı olarak işaretler (ayrıntısı [Prod güvenliği](#prod-güvenliği)
bölümünde).

## hfm'i başlatmak

Hızlıca bakmak için helmfile'ın klasöründe başlatın:

```bash
cd ~/src/infra/helmfile
hfm --open
```

Günlük kullanım için servis olarak kurun; arka planda çalışır ve oturum açılınca başlar:

```bash
hfm service install -f ~/src/infra/helmfile/helmfile.yaml.gotmpl --open
```

Sonra http://127.0.0.1:8766 adresini yer imlerine ekleyin. Başka bir port için `--port` verin.

Açılışta hfm, hangi release'in nerede olduğunu öğrenmek için her ortamda `helmfile build` çalıştırır. Bir
ortam render edilemezse (values dosyasında bir yazım hatası, bozuk bir kustomize patch'i) hfm o ortamı
atlar, sayfanın üstünde hatayı gösteren sarı bir kutu açar ve diğer ortamlarla devam eder. Dosyayı düzeltip
**Reload**'a basın.

## Releases sekmesi

Her satır helmfile'ınızdaki bir release bloğudur. Bir release genelde birden fazla ortamda bulunur; bu
yüzden satır her *kurulumu* listeler: bir cluster ve namespace çifti ile oraya düşen ortamlar. Aynı
cluster ve namespace'i paylaşan iki ortam tek bir kurulumdur ve hfm onu bir kez çalıştırır.

Durum sütunu her kurulumun helmfile ile karşılaştırmasını gösterir:

| Durum | Anlamı |
|-------|--------|
| ✓ in sync | `helmfile diff` değişecek bir şey bulmadı |
| ⚠ out of sync | diff değişiklik buldu: biri cluster'da bir şey değiştirmiş ya da helmfile ilerlemiş |
| ✗ missing on cluster | helm o cluster'da bu release'i tanımıyor |
| ✗ helm failed | release üzerindeki son helm işlemi başarısız olmuş |
| ? unreachable | o context ile cluster 5 saniye içinde cevap vermedi |
| ? status error | cluster cevap verdi ama `helm list` orada başarısız oldu (örneğin yetki yok) |

**Rescan clusters** her kurulum için salt okunur bir diff çalıştırır ve kurulu versiyonları tazeler.
Yalnızca ilgilenmeniz gerekenleri görmek için **Out of sync only**'yi, release, chart, namespace veya
cluster'a göre süzmek için arama kutusunu kullanın. **Show not installed**, her yerde `installed: false`
olan release'leri de listeler.

Bir satıra tıklayınca sağda ayrıntılar açılır: chart, versiyon, release'i kuran ortamlar, dosyadaki
`installed:` ifadesi, `needs` ve her kurulumun durumu.

## Diff ve apply

1. Üzerinde çalışmak istediğiniz release'leri işaretleyin ya da out of sync bir satırda **Diff → Apply**'a
   basın.
2. Açılan panelde ortamları seçin. hfm yalnızca release'lerin kurulu olduğu ortamları sunar.
3. **Diff**'e basın. Her kurulum, tam olarak o release'i seçen bir selector ile `helmfile diff` çalıştırır
   (hfm selector'ı önce `helmfile list` ile doğrular). Çıktı **Jobs** sekmesine canlı akar.
4. Diff'ler bitince hfm her kurulum için eklenen, değişen ve silinen satır sayısını gösteren bir kart
   çıkarır. Birden fazla ortamdan gelen aynı diff'ler gruplanır ("same diff").
5. Uygulamak istediğiniz kartları seçip **Apply**'a basın. Prod'a apply için `PROD` yazmanız gerekir.

hfm'in sizin yerinize yaptığı birkaç şey:

- Diff ve rescan önbellekteki Helm repo index'lerini kullanır; eksik repoları ekler, yalnızca istenen
  chart veya versiyon bulunamazsa ilgili repoyu günceller. Apply güncelleme yapmaz; repo veya chart
  eksikse diff'i yeniden çalıştırın. Versiyon kontrolü repoları günceller. Sabitlenmemiş versiyonlar
  ve versiyon aralıkları güncellemeye kadar önbellekteki sürüme çözülebilir; tekrarlanabilir diff
  için versiyonları sabitleyin.
- Job'lar `--skip-deps` kullanır: yerel chart bağımlılıkları önceden derlenmiş olmalıdır. OCI chart'lar
  Helm repo index'i kullanmaz. Yerelde farklı URL ile tanımlı repo hata verir.
- İki ortam aynı kurulum için *farklı* diff üretirse birini seçmeniz gerekir; ikisini birden aynı
  release'e uygulamaz.
- Diff'ler aynı anda en fazla sekiz tane (config'teki `concurrency:`) çalışır. Apply'lar bağımlılık
  sırasıyla (`needs`) tek tek çalışır.
- hfm bir job başlamadan önce her kube context'ine bir kez sorar (`kubectl version`, 5 sn zaman aşımı).
  Cevap vermeyen bir cluster'daki kurulumlar, helmfile'ın bir dakikalık zaman aşımını beklemeden
  "cluster unreachable" hatasıyla hemen düşer; job'ın geri kalanı yine çalışır. Cluster durumu bunları
  *unreachable* olarak gösterir.
- Çalışan bir job'da **Stop remaining**, o anki release'in bitmesini bekler ve kalanları atlar.

## Updates: yeni chart versiyonları

**Updates** sekmesi daha yeni chart versiyonu olup olmadığına bakar. hfm Helm repolarına doğrudan sorar,
OCI registry'lerinde tag listesini okur (yalnızca herkese açık registry'ler).

- **Helmfile** dosyanızdaki versiyondur, **Clusters** her kurulumun gerçekten onu çalıştırıp
  çalıştırmadığını, **Latest** de mevcut en yeni versiyonu gösterir.
- Bir **Target version** seçip values karşılaştırmasını açın. Karşılaştırma chart'ın varsayılan
  values'unu sizin için önemli olanlara ayırır:
  - *çalışmaz hâle gelen values'unuz*: yeni chart'ın kaldırdığı, sizin ayarladığınız anahtarlar,
  - *değişecek varsayılanlar*: sizin ayarlamadığınız ama varsayılanı değişen değerler,
  - *varsayılanı değişen values'unuz*: sizin değeriniz kalır, ama hâlâ gerekli mi diye bakın.
- **Write to Helmfile**, seçili her release bloğunda yalnızca `version:` satırını değiştirir, dosyanın
  geri kalanına dokunmaz. Ardından hfm yeni versiyonu yaymanız için bir diff başlatmayı önerir.

## Jobs

Her diff ve apply, tam çıktısıyla bir job'dır. Sekme mevcut oturumun job'larını tutar; karar verirken
bir diff'e geri dönebilirsiniz. Job'lar yalnızca bellekte tutulur, yeniden başlatınca silinir.

## Prod güvenliği

hfm aksi söylenmedikçe her ortamı prod sayar. values'unda `tier: test` olan ya da
`~/.config/palamar/hfm.yaml`'da `test_envs:` altında listelenen ortam test ortamıdır. Prod'a apply için
onay penceresine `PROD` yazmanız gerekir. Diff hiçbir şey değiştirmediği için onay istemez.

## Yapılandırma

Hepsi isteğe bağlı. `~/.config/palamar/hfm.yaml`:

```yaml
file: ~/src/infra/helmfile/helmfile.yaml.gotmpl   # hfm her yerden başlatılabilsin
port: 8766
concurrency: 8                                    # paralel diff sayısı
test_envs: [dev, staging]                         # bunlarda PROD onayı istenmez
hosts: [hfm.mybox.internal]                       # arayüz için ek host adları
```

Helmfile şu sırayla aranır: `--file`, `$HFM_FILE`, ortak `palamar.yaml`'daki `helmfile.file` (dosya
varsa), config'teki `file:`, sonra mevcut klasörde sırasıyla
`helmfile.yaml.gotmpl`, `helmfile.yaml`, `helmfile.yml` ve `helmfile.yaml.tmpl`. **Reload** ayarlardan
gelen yolu yeniden okur; böylece yeniden başlatmadan helmfile değiştirebilirsiniz. `--file`, `$HFM_FILE` veya
çalışma klasöründen bulunan yol sabit kalır; değiştirmek için hfm'yi yeniden başlatın.

## Sorun giderme

- **Sayfa açılmıyor, log aynı hatayı tekrarlıyor:** `hfm logs` çalıştırın. Hiçbir ortam render
  edilemiyorsa hfm başlayamaz; tam hatayı görmek için terminalde `helmfile -e <ortam> build` çalıştırın.
- **"cluster unreachable: <context>":** cluster'ın API sunucusu 5 saniye içinde cevap vermedi: VPN
  kapalı, cluster durmuş ya da kubeconfig'teki adres yanlış. `kubectl --context <ad> get ns` hatayı
  gösterir. Bu bilgisayarda olmayan ya da giriş yapılmamış bir context ise helmfile'ın kendi hatasıyla
  düşer.
- **Bütün diff'ler birden hata veriyor:** helmfile `needs`'i tüm release'ler genelinde kontrol eder; tek
  bir yanlış `needs` kaydı (genelde bir release'in adı ya da context'i değiştikten sonra) bütün diff'leri
  bozar. Hata mesajı eksik release'in adını verir.
- **Port kullanımda:** 8766'da başka bir hfm (ya da başka bir şey) var.
  `lsof -nP -iTCP:8766 -sTCP:LISTEN` ne olduğunu gösterir.
