# hfm: Helmfile Manager

Türkçe | [English](hfm.md)

hfm, zaten var olan bir helmfile'ın üstüne bir web sayfası koyar. helmfile'ın yerini almaz: arayüzde
yaptığınız her işlem, sizin yazacağınız `helmfile` ve `helm` komutlarının aynısını kendi kube
context'lerinizle çalıştırır. Sayfa sizi selector yazmaktan, diff çıktısında kaybolmaktan ve neyin nerede
çalıştığını aklınızda tutmaktan kurtarır.

Bu rehber hfm ile sıradan bir günü anlatıyor.

Rehber, Türkçe arayüzdeki adları kullanır. Arayüz İngilizce açılır; dili **⚙ Shared settings** sayfasındaki **Language**
bölümünden, araç tek başına çalışıyorsa kendi üst çubuğundan değiştirebilirsiniz.

## Kurulum

hfm, `palamar`'ın içinde gelir ([README](../README_TR.md)); orada diğer araçların yanında
http://127.0.0.1:8760/hfm/ altında çalışır.
Release'lerde yalnızca palamar var. hfm'yi tek başına çalıştırmak için Go 1.26 veya daha yenisiyle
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
ile cluster'larınızın kube context'leri gerekir. Kurulumları [Gereksinimler](../README_TR.md#gereksinimler)
bölümünde.

hfm her release'i helmfile'ın kullanacağı cluster'a gönderir ve bu cluster Helmfile'da yazmalıdır. Aşağıdakilerden
yazılmış olan ilki geçerlidir:

| Sıra | Nerede | Neyi etkiler |
|------|--------|--------------|
| 1 | hfm'nin ortam değişkenlerinde `HELMFILE_KUBE_CONTEXT` (helmfile'ın `--kube-context`'i) | her şeyi; nadiren istenir |
| 2 | release'in `kubeContext`'i | o release'i |
| 3 | `environments.<ortam>.kubeContext` | o ortamın release'lerini |
| 4 | `helmDefaults.kubeContext` | kalan bütün release'leri |

**hfm, kubectl'de o an seçili olan context'i hiçbir zaman kullanmaz.** Kurulu release'lerinden birinin context'i
olmayan ortam "kube context bulunamadı" hatası verir: hfm bu release'leri yazar, ortamı gizler ve orada hiçbir şey
çalıştırmaz; diğer ortamlar çalışmaya devam eder. Hiçbir ortamda context yoksa hfm açılmaz ve palamar'daki kartında
bu hata görünür.

Context genelde bir ortam değerinden gelir. Değerin adını (burada `cluster`) siz seçersiniz:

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

`tier: test` bir ortamı test ortamı olarak işaretler. Sizin ortamlarınız bunu başka türlü söylüyorsa, ör.
`stage: nonprod`, bunu hfm'ye [Prod güvenliği](#prod-güvenliği) bölümündeki gibi bildirin.

### Helmfile nasıl yazılmış olabilir?

hfm ortamları helmfile'dan ya da `bases:` altındaki dosyalardan okur. Bu bölümde şablon olmamalıdır. Hiç ortam
tanımlamayan bir helmfile'da helmfile'ın kendi `default` ortamı kullanılır ve prod sayılır.

Release'ler istediğiniz girintiyle yazılabilir; `{{ if }}` bazılarını bir ortamın dışında bırakabilir. hfm bir
release'in dosyadaki hangi bloktan geldiğini anlayamazsa (ör. `{{ range }}` kullanıldığında) **Helmfile'a yaz**
dışında her şey çalışır; bu versiyonları elle değiştirin.

Şunlar desteklenmez:

- dosya olarak bir `helmfile.d` klasörü ve iç içe `helmfiles:` içindeki release'ler (listede görünmezler): bu
  helmfile'ları tek tek açın,
- `condition:`: hfm böyle bir release'i, koşulu kapalı olan ortamda da kurulu gösterir. Yerine `installed:`
  kullanın.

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
**Yeniden yükle**'ye basın.

## Release'ler sekmesi

Her satır helmfile'ınızdaki bir release bloğudur. Bir release genelde birden fazla ortamda bulunur; bu
yüzden satır her *kurulumu* listeler: bir cluster ve namespace çifti ile oraya düşen ortamlar. Aynı
cluster ve namespace'i paylaşan iki ortam tek bir kurulumdur ve hfm onu bir kez çalıştırır.

Durum sütunu her kurulumun helmfile ile karşılaştırmasını gösterir:

| Durum | Anlamı |
|-------|--------|
| ✓ senkron | `helmfile diff` değişecek bir şey bulmadı |
| ⚠ senkron değil | diff değişiklik buldu: biri cluster'da bir şey değiştirmiş ya da helmfile ilerlemiş |
| ✗ cluster'da yok | helm o cluster'da bu release'i tanımıyor |
| ✗ helm hatası | release üzerindeki son helm işlemi başarısız olmuş |
| ? erişilemiyor | o context ile cluster 5 saniye içinde cevap vermedi |
| ? durum okunamadı | cluster cevap verdi ama `helm list` orada başarısız oldu (örneğin yetki yok) |

**Cluster'ları yeniden tara** her kurulum için salt okunur bir diff çalıştırır ve kurulu versiyonları tazeler.
Yalnızca ilgilenmeniz gerekenleri görmek için **Yalnızca senkron olmayanlar**'ı, release, chart, namespace veya
cluster'a göre süzmek için arama kutusunu kullanın. **Kurulu olmayanları göster**, her yerde `installed: false`
olan release'leri de listeler.

Bir satıra tıklayınca sağda ayrıntılar açılır: chart, versiyon, release'i kuran ortamlar, dosyadaki
`installed:` ifadesi, `needs` ve her kurulumun durumu.

## Diff ve apply

1. Üzerinde çalışmak istediğiniz release'leri işaretleyin ya da senkron olmayan bir satırda **Diff → Uygula**'ya
   basın.
2. Açılan panelde ortamları seçin. hfm yalnızca release'lerin kurulu olduğu ortamları sunar.
   Her kutu bir kube context'tir, yani bir cluster; içinde oraya kurulan ortamlar yazar. Release'leri birden fazla
   cluster'a giden ortamın kutusunda hepsinin adı bulunur.
3. **Diff**'e basın. Her kurulum, tam olarak o release'i seçen bir selector ile `helmfile diff` çalıştırır
   (hfm selector'ı önce `helmfile list` ile doğrular). Çıktı **İşler** sekmesine canlı akar.
4. Diff'ler bitince hfm her kurulum için eklenen, değişen ve silinen satır sayısını gösteren bir kart
   çıkarır. Birden fazla ortamdan gelen aynı diff'ler gruplanır ("same diff").
5. Uygulamak istediğiniz kartları seçip **Uygula**'ya basın. Prod'a uygulamak için `PROD` yazmanız gerekir.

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
- Diff'ler aynı anda en fazla sekiz tane (ayarlardaki `concurrency:`) çalışır. Apply'lar bağımlılık
  sırasıyla (`needs`) tek tek çalışır.
- hfm bir job başlamadan önce her kube context'ine bir kez sorar (`kubectl version`, 5 sn zaman aşımı).
  Cevap vermeyen bir cluster'daki kurulumlar, helmfile'ın bir dakikalık zaman aşımını beklemeden
  "cluster unreachable" hatasıyla hemen düşer; job'ın geri kalanı yine çalışır. Cluster durumu bunları
  *unreachable* olarak gösterir.
- hfm, diff'in başında ve her release'in apply'ından hemen önce ortamı bir kez daha render eder. Release artık
  sayfada görünen kube context'e ve namespace'e gitmiyorsa ya da ortam test'ken prod (veya tersi) olmuşsa komutu
  çalıştırmaz: **Yeniden yükle**'ye basıp diff'i yeniden alın. Bu kontrol ile helmfile'ın başlaması arasındaki
  kısa anda yapılan bir değişiklik fark edilmez.
- Çalışan bir job'da **Kalanları durdur**, o anki release'in bitmesini bekler ve kalanları atlar.

## Helm'e ait olmayan CRD'ler

Helm, chart'ın `crds/` dizinini yalnızca ilk kurulumda uygular ve hiç güncellemez. Bir release'e ait olan
CRD ise release kaldırıldığında ya da atomic bir ilk kurulum geri alındığında silinir; o türdeki bütün
nesneler de onunla birlikte gider. Bu yüzden birçok ekip CRD'leri release'den önce kendisi `kubectl` ile
uygular. hfm bu adımı sizin için yapabilir.

Helmfile'ınızın yanına bir `crds.yaml` koyun. Her üst seviye anahtar bir release adıdır. hfm dosyayı her
diff'te yeniden okur, yeniden yüklemek gerekmez:

```yaml
# crds.yaml, helmfile.yaml(.gotmpl) ile aynı dizinde
gateway:                          # helmfile'daki release adı
  ref: v2.9.2                     # sources içindeki {ref} yerine geçer; chart sürümüyle aynı tutun
  sources:                        # URL ya da yol (bu dosyaya göre göreli), her biri bir kubectl -f
    - https://raw.githubusercontent.com/acme/gateway/{ref}/deploy/crds.yaml
  extra:                          # release'in ihtiyaç duyduğu diğer setler; önce, isim sırasıyla uygulanır
    gateway-api:
      ref: v1.7.0                 # her setin kendi ref'i vardır
      sources:
        - https://github.com/kubernetes-sigs/gateway-api/releases/download/{ref}/standard-install.yaml
  force_conflicts: false          # isteğe bağlı, aşağıya bakın

db-operator:                      # kustomize release'i: ref'i kustomization'daki etiketle aynı tutun
  ref: 4f1c2e7
  sources:
    - https://raw.githubusercontent.com/acme/db-operator/{ref}/config/crd/bases/acme.io_databases.yaml
    - crds/acme.io_backups.yaml
```

Dosyada listelenen bir release'in diff'ini aldığınızda hfm, release kartlarının yanına bir **CRDs** kartı
(*CRD · kubectl* rozeti) ekler:

- CRD'ler cluster-scoped olduğu için kart ortam başına değil, kube context başına birdir: aynı
  cluster'daki iki ortam tek kartı paylaşır. O ortamlardan biri prod ise kart PROD olarak işaretlenir.
- Kart `kubectl --context <ctx> diff --server-side -f <kaynak> …` çalıştırır, değişen ve yeni eklenen
  nesneleri gösterir. Server-side apply kullanılır, çünkü büyük CRD'ler client-side apply'ın yazdığı
  annotation'a sığmaz.
- **Uygula**'da seçili CRD kartları önce çalışır: `kubectl … apply --server-side`, diff'in karşılaştırdığı
  kaynaklarla birebir aynı (arada `crds.yaml` değişse de uygulanan değişmez). CRD'ler başarısız olursa
  arkalarındaki release'ler atlanır.
- Senkron taramaları (**Cluster'ları yeniden tara**) yalnızca release'leri karşılaştırır; CRD'ler diff aldığınızda
  kontrol edilir.

`force_conflicts: true`, diff ve apply'a `--force-conflicts` ekler. Bu ayar olmadan başka bir field
manager'a ait bir alan kartı `Error from server (Conflict)` ile durdurur. İlk kez client-side uygulanmış
CRD'lerde (sahip `kubectl-client-side-apply`) görülen budur: bunları sizin kubectl'iniz dışında hiçbir
şey yönetmiyorsa o release için ayarı açın; aksi halde önce alanın sahibini bulun
(`kubectl get crd <ad> --show-managed-fields -o yaml`). Bir release'in tüm kaynakları tek kubectl
çağrısıyla uygulandığından, bir `extra` setindeki ayar bütün release'i kapsar.

Bozuk bir `crds.yaml` diff'i ayrıştırma hatasıyla durdurur; dosya yoksa ya da bu liste değil de
bir Kubernetes manifest'iyse özellik kapalıdır. CRD kartları için `PATH`'te `kubectl` olmalıdır. Windows'ta `kubectl diff` ayrıca `PATH`'te bir `diff` programı ister; Git for
Windows'unki `C:\Program Files\Git\usr\bin` klasöründedir. Aynı örnek [`examples/crds.yaml`](../examples/crds.yaml) içindedir.

## Güncellemeler: yeni chart versiyonları

**Güncellemeler** sekmesi daha yeni chart versiyonu olup olmadığına bakar. hfm Helm repolarına doğrudan sorar,
OCI registry'lerinde tag listesini okur (yalnızca herkese açık registry'ler).

- **Helmfile** dosyanızdaki versiyondur, **Cluster'lar** her kurulumun gerçekten onu çalıştırıp
  çalıştırmadığını, **En yeni** de mevcut en yeni versiyonu gösterir.
- Bir **Hedef sürüm** seçip values karşılaştırmasını açın. Karşılaştırma chart'ın varsayılan
  values'unu sizin için önemli olanlara ayırır:
  - *çalışmaz hâle gelen values'unuz*: yeni chart'ın kaldırdığı, sizin ayarladığınız anahtarlar,
  - *değişecek varsayılanlar*: sizin ayarlamadığınız ama varsayılanı değişen değerler,
  - *varsayılanı değişen values'unuz*: sizin değeriniz kalır, ama hâlâ gerekli mi diye bakın.
- **Helmfile'a yaz**, seçili her release bloğunda yalnızca `version:` satırını değiştirir, dosyanın
  geri kalanına dokunmaz. Ardından hfm yeni versiyonu yaymanız için bir diff başlatmayı önerir.

## İşler

Her diff ve apply, tam çıktısıyla bir job'dır. Sekme mevcut oturumun job'larını tutar; karar verirken
bir diff'e geri dönebilirsiniz. Job'lar yalnızca bellekte tutulur, yeniden başlatınca silinir.

## Prod güvenliği

hfm aksi söylenmedikçe her ortamı prod sayar. Prod'a apply için onay penceresine `PROD` yazmanız gerekir. Diff
hiçbir şey değiştirmediği için onay istemez.

Hiçbir ayar yoksa, doğrudan helmfile'a yazılmış değerleri arasında `tier: test` olan ortam test ortamıdır. Test
ortamlarını başka türlü işaretliyorsanız palamar'ın **⚙ Ortak ayarlar** sayfasındaki **Helmfile** bölümünü
kullanın ya da aynı ayarları dosyaya yazın:

```yaml
# ~/.config/palamar/palamar.yaml
helmfile:
  test_key: stage              # bakılacak değer (varsayılan: tier)
  test_values: [nonprod, dev]  # bunlardan biriyse test ortamıdır (varsayılan: test)
  test_envs: [sandbox]         # değerleri ne olursa olsun test sayılacak ortamlar
```

- `test_key` ve `test_values` varsayılan kurala eklenmez, onun yerine geçer. Yukarıdaki örnekte yalnızca
  `tier: test` yazan bir ortam prod sayılır. `test_envs` ise hangi kural geçerliyse ona eklenir.
- `test_key` en üst düzeydeki bir değerdir ve birebir karşılaştırılır: `Nonprod`, `nonprod` ile aynı değildir.
- `test_key` ya da `test_values` yazılıysa hfm, helmfile'ın hesapladığı son değere bakar. Değer bu yüzden ortamın
  bir values dosyasından da gelebilir. `test_key: tier` yazdığınızda da böyledir.
- Değeri ortamın kendisi vermelidir. Helmfile'ınızda, varsayılanları bütün ortamlara ulaşan en üst düzey bir
  `values:` bölümü de varsa, yalnızca oradan ya da bir `.gotmpl` dosyasından gelen değer sayılmaz. Böyle bir ortamı
  `test_envs` altına yazın.
- Boş ya da yanlış yazılmış bir ayar hiçbir ortamı test ortamı yapmaz.
- Değişiklik **Yeniden yükle** ile geçerli olur. Ortam artık prod ise, daha önce alınmış bir diff'in apply'ı da
  `PROD` ister.

## Yapılandırma

Hepsi isteğe bağlı. `~/.config/palamar/hfm.yaml`:

```yaml
file: ~/src/infra/helmfile/helmfile.yaml.gotmpl   # hfm her yerden başlatılabilsin
port: 8766
concurrency: 8                                    # paralel diff sayısı
test_key: stage                                   # bkz. "Prod güvenliği"
test_values: [nonprod, dev]
test_envs: [sandbox]                              # bunlarda PROD onayı istenmez
hosts: [hfm.mybox.internal]                       # arayüz için ek host adları
```

`file`, `concurrency`, `test_key`, `test_values` ve `test_envs` ortak `palamar.yaml`'daki `helmfile:` bölümüne de
yazılabilir; **⚙ Ortak ayarlar** sayfası onları orada düzenler. Her biri için önce `palamar.yaml`'a, sonra
`hfm.yaml`'a, en son varsayılana bakılır. `test_key` ve `test_values` birlikte değerlendirilir: ikisi de,
herhangi birini içeren ilk dosyadan alınır. `--concurrency` iki dosyadan da önce gelir. Yeni `concurrency` değeri
bir sonraki diff'te geçerli olur. hfm servisini daha eski bir sürümle kurduysanız `hfm service install`
komutunu yeniden çalıştırın, çünkü eski servis sabit bir `--concurrency` ile başlatılıyordu.

Helmfile şu sırayla aranır: `--file`, `$HFM_FILE`, ortak `palamar.yaml`'daki `helmfile.file` (dosya
varsa), config'teki `file:`, sonra mevcut klasörde sırasıyla
`helmfile.yaml.gotmpl`, `helmfile.yaml`, `helmfile.yml` ve `helmfile.yaml.tmpl`. **Yeniden yükle** ayarlardan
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
