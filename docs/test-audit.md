# Audit della test suite — gip

Ambito: tutti i `*_test.go` di `cmd/gip/` e `lib/core/` (17 file, ~4.450 righe, 132 funzioni `Test*`).
Stato misurato al commit `e3a2483`: `go test -mod vendor -count=1 -cover ./...` → **tutto verde**.

| Package | Durata | Coverage (in-process) |
|---|---|---|
| `lib/core` | 0,03 s | 86,6 % |
| `cmd/gip` | 35,3 s | 22,9 % (*la maggior parte dei test esegue il binario in un sottoprocesso: quel codice non viene contato*) |

## Stato delle issue

Le issue di priorità **Alta (T-01…T-05)** e **Media (T-06…T-15)** sono risolte; le **Basse (T-16…T-20)** in buona parte sono state assorbite dalla riscrittura (nomi dei test, commenti storici, messaggi "got/want", `os.Unsetenv`, testdata YAML/JSON confrontati).

| Dopo | `lib/core` | `cmd/gip` |
|---|---|---|
| Durata | ~0,1 s | ~20 s (da ~35 s) — binario compilato una volta |
| Coverage in-process | 86,6 % | 26,1 % (da 22,9 %) |
| Coverage end-to-end (`GIP_E2E_COVERDIR`) | 83,3 % | **82,3 %** |
| `-race` | ok | ok |

Verifica per mutazione (codice di produzione alterato temporaneamente, poi ripristinato): `--timeout` ignorato, `--jobs` di default a 1 e barra di avanzamento errata vengono ora tutti rilevati; con la suite precedente passavano.

---

## 1. Valutazione sintetica (stato iniziale)

**Punteggio complessivo: 68 / 100**

| Area | Voto | Nota |
|---|---|---|
| Naming | 7/10 | Per lo più descrittivo; alcuni nomi generici o fuorvianti |
| Descrizione / leggibilità | 7/10 | Commenti di intento buoni; test lunghi con più scenari |
| Commenti | 6/10 | Diversi commenti storici, obsoleti o in contraddizione con il codice |
| Precisione delle verifiche | 6/10 | Ottima su parser e JSON; debole sui codici di uscita e sui test di timing |
| Copertura semantica | 7/10 | Edge case ricchi (injection, porcelain, tag); mancano concorrenza e output |
| Determinismo / stabilità | 5/10 | Soglie a tempo reale, config git dell'utente ereditata, side effect su `/tmp` |
| Manutenibilità | 6/10 | Helper buoni ma frammentati; binario ricompilato 48 volte |

### Punti di forza
- **Integration test con repository git reali** (`setupBranchRepo`, `setupFilterRepos`, `setupReleaseRepos`, `newCheckFixture`): verificano il comportamento osservabile (fast-forward effettivo, `rev-parse` prima/dopo, branch corrente invariato).
- **Table-driven test** usati con costanza (`TestHoistGlobalFlags`, `TestGitStateFilterSkipReason`, `TestErrorHint`, `TestSameRepository`, `TestParsePorcelain`, `TestGitVersionAtLeast`).
- **Test di sicurezza**: la prevenzione dell'option injection (`-x`, `--upload-pack=…`) è verificata su quasi tutti i metodi di `GitCommands`.
- **Asserzioni precise sul contratto JSON**: `TestOpResultToJSON` verifica lo stato campo per campo, i campi omessi e l'assenza dei campi rimossi dallo schema 2.
- **Igiene delle API di test**: `t.Helper()`, `t.TempDir()`, `t.Setenv()`, `t.Chdir()` usati quasi ovunque; i fallimenti stampano stdout/stderr del comando.
- **Mock che registra le chiamate** (`mockGitWrapper.requests`): argomenti, working dir e flag `remote` verificati esattamente, numero di chiamate incluso (`checkStatusInfoCalls`).

### Principali criticità
1. Test di timing che **passano anche se il comando fallisce subito** (exit status ignorato).
2. **Test tautologici o senza asserzioni** (`TestProgressBar`, `TestIsTTY_Pipe`, `TestErrorsLastFlag`).
3. **Ambiente non isolato**: la config git globale/di sistema dello sviluppatore entra nei test; un test cancella `/tmp/gip` sulla macchina reale.
4. **Costo e coverage**: binario ricompilato 48 volte (~35 s), coverage di `cmd/gip` non misurabile perché il codice gira in sottoprocesso.
5. **Asserzioni deboli sui codici di uscita**: molti test accettano qualsiasi exit ≠ 0, ma il programma ne definisce due distinti (1 e 2).

---

## 2. Issue

Formato: **ID · Priorità · Titolo** → Problema / Perché / Fix.

### Priorità ALTA

#### T-01 · ALTA · I test di timing ignorano l'esito del comando (falsi positivi)
**File**: `cmd/gip/main_test.go` — `TestPullRunsInParallel` (l. 136), `TestFetchRunsInParallel` (535), `TestFetchRespectsTimeout` (584), `TestExecCommand_RespectsTimeout` (662), `TestPullRespectsTimeout` (695).

**Problema**: `exec.Command(...).Run()` scarta l'errore; l'unica verifica è `elapsed < soglia`. Se il binario esce subito (flag sconosciuto, config non valida, panic), il tempo è minimo e il test **passa**. `TestPullRespectsTimeout` si protegge solo da un messaggio specifico (`flag provided but not defined`). Inoltre le soglie a tempo reale (3,5 s / 2,5 s) sono fragili su CI lente.

**Perché è un problema**: il test non distingue "parallelo/timeout funzionante" da "non ha fatto niente".

**Fix**:
```go
// 1) verificare l'esito
stdout, stderr, code := runGip(t, bin, "-f", cfg, "--json", "fetch", "--timeout=1")
require(code == exitFailure)
require(project["error"] contains "timed out after 1s")

// 2) parallelismo senza orologio: il fake git registra start/end
//    fake git:  echo "start $$" >> log; sleep 1; echo "end $$" >> log
//    assert: nel log compaiono due "start" prima del primo "end"
```
Tenere la soglia temporale solo come guardia larga (es. < 8 s), non come unico oracolo.

---

#### T-02 · ALTA · `TestProgressBar` verifica una copia della logica, non il codice di produzione
**File**: `cmd/gip/tracker_test.go:58`.

**Problema**: il test ricalcola `filled := done*width/total` e costruisce la barra **dentro il test**; non chiama `tracker.drawProgress` (`tracker.go:264`). Passa anche se la funzione di produzione viene rotta o cancellata.

**Fix**: estrarre una funzione pura e testarla, oppure testare `drawProgress` su un writer in memoria.
```go
func progressBar(done, total, width int) string // in tracker.go
// test
assert progressBar(1, 4, 20) == strings.Repeat("█",5)+strings.Repeat("░",15)
assert progressBar(0, 0, 20) non va in panic // total == 0: boundary
```

---

#### T-03 · ALTA · Test senza asserzioni o con asserzioni vacue
| Test | Problema |
|---|---|
| `TestIsTTY_Pipe` (`tracker_test.go:78`) | Nessuna asserzione (`_ = isTTY(nil)`). Il nome dice "Pipe" ma passa `nil`. |
| `TestErrorsLastFlag` (`main_test.go:357`) | Il fixture non produce errori (il commento lo ammette); verifica solo che ci sia `OK:`. Passa anche se `--errors-last` viene ignorato. |
| `TestTagFilterStatus` (`main_test.go:386`) | Solo asserzione negativa (`repo2` assente). Passa anche se non viene processato nessun repo. |
| `TestErrorOutputNoBanner` (`main_test.go:149`) | Solo negativa; passa anche con output vuoto o crash. |
| `TestProjectsListRepoValidation` (`utils_test.go:85`) | Il nome parla di validazione, ma i warning restituiti vengono scartati (`_`); verifica solo `repoProvider()`. |
| `TestReleases/match` (`releases_test.go:189`) | Se la riga `ahead` manca, il ciclo non asserisce nulla. |

**Fix** (esempi):
```go
// IsTTY: file regolare → false, pipe → false
r, w, _ := os.Pipe(); assert !isTTY(w); assert !isTTY(nil)

// ErrorsLast: fixture con un repo rotto (.git vuoto) e uno ok;
// assert: la riga d'errore del repo rotto compare DOPO quella del repo ok.

// TagFilter: assert out contiene "repo1" E non contiene "repo2"; in JSON assert len(projects)==1.

// RepoValidation: _, warnings, _ := projectsList(f); assert warnings contiene "norepo" e "repository".
```

---

#### T-04 · ALTA · Test non isolati dalla configurazione git dello sviluppatore
**File**: `runGit` (`branches_test.go:12`), tutti i test che eseguono il binario, `TestInitCommand*`.

**Problema**: solo `ssh_test.go` imposta `GIT_CONFIG_GLOBAL`/`GIT_CONFIG_NOSYSTEM`. Altrove `commit.gpgsign=true`, `pull.rebase`, `init.defaultBranch`, hook globali o `url.*.insteadOf` dell'utente cambiano l'esito. Il commento in `TestBranchesStatusAndPull` («fatal with pull.rebase=true») mostra che è già successo. `TestInitCommand` usa `git init` senza `-q` né identità.

**Fix**: un `TestMain` che isola l'ambiente una volta per tutte (vale anche per i sottoprocessi):
```go
func TestMain(m *testing.M) {
    os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
    os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
    os.Setenv("GIT_AUTHOR_NAME", "t") /* … COMMITTER … */
    os.Setenv("GIT_TERMINAL_PROMPT", "0")
    os.Exit(m.Run())
}
```

---

#### T-05 · ALTA · Side effect sul filesystem reale
**File**: `lib/core/git_test.go:84` — `os.RemoveAll(tc.dirpath)` con `dirpath = "/tmp/gip"`.

**Problema**: cancella una directory reale della macchina dello sviluppatore (potrebbe essere un clone vero di gip). È anche inutile: l'executor è un mock e non tocca il disco.

**Fix**: rimuovere la riga; dove serve un path usare `t.TempDir()`. Allo stesso modo sostituire `os.CreateTemp("", …)` + `defer os.Remove` (`utils_test.go:91, 139`) con `filepath.Join(t.TempDir(), "cfg.yml")`.

---

### Priorità MEDIA

#### T-06 · MEDIA · Binario ricompilato 48 volte; coverage end-to-end non misurata
**Problema**: `buildBinary` è chiamata in ogni test (47 chiamate, 28 solo in `main_test.go`, più la build separata di `TestMainExitCode_Failure`). Il package impiega ~35 s, quasi tutti in `go build`. Il codice eseguito nel sottoprocesso non entra nella coverage (22,9 %), quindi non si vede quali handler `doX` restano scoperti.

**Fix**:
```go
var gipBin string
func TestMain(m *testing.M) {
    dir, _ := os.MkdirTemp("", "gip-bin")
    gipBin = filepath.Join(dir, binaryName("gip"))
    exec.Command("go", "build", "-mod", "vendor", "-cover", "-o", gipBin, ".").Run()
    code := m.Run(); os.RemoveAll(dir); os.Exit(code)
}
// e GOCOVERDIR=… nei sottoprocessi + `go tool covdata percent` per la coverage e2e
```

---

#### T-07 · MEDIA · Stato globale di package modificato senza ripristino
**File**: `utils_test.go` (5 copie di `if ui == nil { ui, _ = clui.NewClui(...) }` oltre a `setupTestUI`), `exitcodes_test.go:31` (`strictMode`).

**Problema**: l'esito dipende dall'ordine di esecuzione (il primo test che inizializza `ui` decide la verbosità per tutti); impedisce `t.Parallel()`. Il blocco di inizializzazione è duplicato invece di usare l'helper già esistente.

**Fix**: un solo helper con ripristino:
```go
func withGlobals(t *testing.T, strict bool) {
    oldUI, oldStrict := ui, strictMode
    ui, strictMode = newQuietUI(), strict
    t.Cleanup(func() { ui, strictMode = oldUI, oldStrict })
}
```

---

#### T-08 · MEDIA · Codici di uscita verificati come "≠ 0" invece del valore esatto
**File**: `TestMainExitCode_Failure`, `TestExecCommand_NoArgs`, `TestExecCommand_FailingCommand`, `TestPullDirtyRequiresForce`, `TestEmptyLocalPathIsError`, `TestPullErrorsWhenDirtyCheckFails`, `TestExecFilterErrorDoesNotRun`, `TestCheckCommand*`, `releases --min -1`.

**Problema**: il programma distingue `exitFailure` (1) da `exitUsage` (2); un errore di configurazione scambiato per un errore di progetto passerebbe. `TestMainExitCode_Failure` duplica inoltre il caso "configuration file not readable" di `TestExitCodes`, con una riga morta e un commento contraddittorio (l. 29–30).

**Fix**: usare ovunque `runGip` e asserire il valore: `if code != exitUsage { … }`. Eliminare `TestMainExitCode_Failure`.

---

#### T-09 · MEDIA · `lib/core/exec_test.go`: verificato solo `err == nil`
**Problema**: `TestCommandRunner_Run_Success` non controlla lo stdout (`hello\n`); `_WorkingDir` esegue `ls` senza verificare la directory in cui gira; `_ContextCancelled` e `_CommandNotFound` non verificano `ExitCode == -1` né il tipo d'errore; `_FailingCommand` non verifica `ExitCode == 1`.

**Fix**:
```go
res, err := runner.Run(ctx, dir, "pwd", nil)
assert err == nil && strings.TrimSpace(res.Stdout) == dir   // (EvalSymlinks su macOS)
res, err = runner.Run(cancelledCtx, dir, "sleep", []string{"10"})
assert errors.Is(err, context.Canceled) && res.ExitCode == -1
```

---

#### T-10 · MEDIA · Test lunghi con più scenari e stato riusato
**File**: `TestExitCodes` (tabella + 3 scenari aggiuntivi), `TestActionableErrors`, `TestCLIOutputHygiene`, `TestInitPortableAndScriptable` (6 scenari), `TestCommandRunner_Run_Result`, `TestGitCommands_RemoteURLs`, `TestGitCommands_UnreachableTags`, `TestGitCommands_Pull/Fetch/Status` (injection in coda).

**Problema**: il primo `t.Fatalf` nasconde i fallimenti successivi; il report non dice quale scenario è rotto. In `TestExitCodes` la stessa variabile `env` viene decodificata due volte: `json.Unmarshal` **unisce** le mappe (`SkippedBy`), quindi la seconda asserzione può leggere chiavi della prima esecuzione.

**Fix**: un `t.Run` per scenario, con variabili nuove per ogni decodifica:
```go
t.Run("strict reports missing as error", func(t *testing.T) { var env envelope; … })
t.Run("skip kind is missing",            func(t *testing.T) { var env envelope; … })
```

---

#### T-11 · MEDIA · Mock duplicati e test ridondanti in `lib/core`
**Problema**: `testGitWrapper`/`testGitWrapperSuccess` (`runcmd_test.go`) duplicano `mockGitWrapper` (`git_test.go`); `TestPullSuccess`/`TestCloneSuccess` duplicano `TestGitCommands_Pull`/`_Clone` senza verificare gli argomenti. La costruzione `&GitCommands{ui: clui.DefaultClui(), executor: mock}` è ripetuta ~40 volte e scrive su stdout reale (rumore nei log). CLAUDE.md dice che `mockGitWrapper` è in `stubs_test.go`, ma è in `git_test.go`.

**Fix**: spostare `mockGitWrapper` in `stubs_test.go`, rimuovere i due wrapper ridondanti (o tenerne solo i casi d'errore, convertiti a `mockGitWrapper{result: failing}`), aggiungere:
```go
func newTestGit(t *testing.T, m *mockGitWrapper) (*GitCommands, *bytes.Buffer, *bytes.Buffer)
```

---

#### T-12 · MEDIA · Configurazioni YAML costruite a mano in molte varianti
**Problema**: `makeConfig`, `makeConfigWithTags`, `checkConfigEntry` e almeno 10 `fmt.Sprintf` inline producono YAML concatenando stringhe, senza escaping: un path con `:`, `#`, spazi iniziali o backslash Windows produce YAML diverso da quello atteso.

**Fix**: un builder che serializza il modello reale:
```go
cfg := newConfig(t).
    Project("repo1", dir).Tags("work").
    Project("repo2", dir2).Policy("never").
    Write()           // yaml.Marshal([]gipProject) → file in t.TempDir()
```

---

#### T-13 · MEDIA · JSON letto come `map[string]interface{}` con type assertion senza controllo
**File**: `results_test.go`, `filters_test.go` (`byName`), `exitcodes_test.go`.

**Problema**: `got["exec"].(map[string]interface{})` va in **panic** (non in fallimento leggibile) se il campo manca; i confronti con `2.0`/`0.0` sono fragili. I tipi `listOutputJSON`/`checkOutputJSON` esistono già e sono usati solo in parte.

**Fix**: decodificare nei tipi del package (o in struct di test tipizzate). Per lo schema valutare un golden file con i campi volatili (`timestamp`, `duration_ms`, path) normalizzati.

---

#### T-14 · MEDIA · Portabilità incoerente dei fake git e dei comandi esterni
**Problema**: alcuni test gestiscono Windows (`.bat`), altri usano `sh`, `sleep`, `false`, `touch`, `pwd`, `ls`, `/dev/null` senza skip (`TestExecCommand_*`, `ssh_test.go`, `TestEmptyLocalPathIsError`, `TestExecFilterErrorDoesNotRun`). `makeSlowGit(t, dir, 0)` è usato come "git istantaneo".

**Fix**: sostituire gli script shell con il pattern *helper process* di Go: il binario di test fa da fake git, è portabile e configurabile.
```go
// fake git = os.Args[0] -test.run=TestHelperGit, comportamento via env:
// FAKEGIT_SLEEP=2  FAKEGIT_STATUS_EXIT=128  FAKEGIT_LOG=/path
func TestHelperGit(t *testing.T) { if os.Getenv("GIP_FAKE_GIT") != "1" { return } … os.Exit(n) }
```
In alternativa: un unico `requireUnix(t)` applicato in modo uniforme.

---

#### T-15 · MEDIA · Lacune di copertura semantica
Casi non coperti o coperti solo indirettamente:
- **Concorrenza**: nessun test di `tracker.record` chiamato da N goroutine; la suite non viene eseguita con `-race` (aggiungere `go test -race ./...` in `.sdlc/check`).
- **Output in-process**: `printSummary` (ordinamento con `errorsLast`, colori ON/OFF) e `printJSON` non hanno unit test; sono verificati solo tramite binario.
- **Boundary**: `drawProgress` con `total == 0`; `--jobs` molto grande; `--timeout=0`.
- **Configurazione**: `GIP_FILE` che punta a un file inesistente; JSON malformato; `disabled: true` combinato con `list --all`.
- **Errori di `pull --all`**: clone che fallisce (URL non valido) → errore per progetto, exit 1.
- **`--noop`** verificato solo per `pull`.

---

### Priorità BASSA

#### T-16 · BASSA · Naming generico o fuorviante
| Attuale | Problema | Proposta |
|---|---|---|
| `TestPullError`, `TestStatusSuccess`, `TestCloneError` | Non dicono né la condizione né l'esito | `TestPull_ExecutorFails_WrapsError` |
| `TestStatusArguments` | Non dice cosa verifica | `TestStatusArguments_UntrackedFalse_AddsNoFlag` |
| `TestIsTTY_Pipe` | Non usa una pipe | `TestIsTTY_NonTerminal_ReturnsFalse` |
| `TestBranchesAbsentKeepsBehaviour` | Verifica anche dedup/trim/scarto `-x` | Separare in `…_NoBranches_Empty` e `…_DedupTrimAndRejectOptions` |
| `makeSlowGit(t, d, 0)` | "slow" con delay 0 | `makeFakeGit(t, dir, delay)` |
| `TestProjectsListRepoValidation` | Non verifica la validazione | `TestProjectsList_MissingRepository_Warns` |

Stili misti (`TestX_Y`, `TestXDoesY`, `TestX`): adottare `Test<Unit>_<Condizione>_<Esito>` per i nuovi test. Refuso: `"Expectederror"` (`runcmd_test.go`, 3 volte).

---

#### T-17 · BASSA · Commenti storici, obsoleti o contraddittori
- `main_test.go:29` — riga morta `buildCmd.Dir = filepath.Dir(binPath) // actually we need to run it in the package dir`, sovrascritta subito dopo.
- `main_test.go:112, 148, 674` — «This test fails before the … fix»: storia del codice, non comportamento; va nel messaggio di commit.
- `main_test.go:248, 306, 331` — riferimenti `UX-06`, `UX-01` a un tracker esterno, senza link.
- `main_test.go:366–371` — ragionamento lasciato a metà ("actually let's use…") che contraddice il nome del test.
- `utils_test.go:104` — «the core fix», senza contesto.
- `output_test.go:86` — `gitStderrError` dice «as the git wrapper does» ma è solo `errors.New`: eliminare l'helper o farlo usare il formato reale di `core`.
- `CLAUDE.md` — la posizione di `mockGitWrapper` non è aggiornata (vedi T-11).

---

#### T-18 · BASSA · Messaggi di asserzione poco informativi
`t.Errorf("got %+v", info)` (`git_test.go:597, 608, 616`), `t.Fatalf("Run = %+v, %v", …)`, `t.Errorf("counts = %+v", n)`: manca il valore atteso. Formato consigliato: `"<funzione>(<input>) = %v, want %v"`.

---

#### T-19 · BASSA · `TestConfigParsingYaml/Json`: solo conteggio
Verificano `len == 3` con `t.Errorf` (l'esecuzione continua anche dopo un errore di parsing). Usare `t.Fatalf` sull'errore e confrontare nome/path/policy/tag del primo progetto con `reflect.DeepEqual`, così YAML e JSON sono verificati come equivalenti.

---

#### T-20 · BASSA · Variabile d'ambiente rimossa senza ripristino
`utils_test.go:22` — `os.Unsetenv("GIP_TEST_UNSET")` modifica l'ambiente del processo senza ripristino. Usare `t.Setenv("GIP_TEST_UNSET", "")` seguito da `os.Unsetenv`, così `t.Setenv` registra il ripristino. Rischio basso perché il nome è dedicato.

---

## 3. Piano d'azione suggerito

| Ordine | Issue | Effort stimato |
|---|---|---|
| 1 | T-05, T-02, T-03 | S — correzioni locali, rimuovono falsi positivi e rischi |
| 2 | T-04 + T-06 (`TestMain` unico: isolamento git + build una sola volta) | S/M — dimezza la durata della suite |
| 3 | T-01, T-08 | M — esiti esatti, parallelismo senza orologio |
| 4 | T-11, T-12, T-13, T-07 | M — helper/builder comuni, migliore manutenibilità |
| 5 | T-14, T-15 | M/L — portabilità e nuovi casi (race, output in-process) |
| 6 | T-09, T-10, T-16–T-20 | S — pulizia continua, anche contestuale ad altre modifiche |
