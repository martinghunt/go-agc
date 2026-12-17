# Design and implementation plan

## Proposed package API

```go
package agc

type Sample struct {
	Name string
}

type ContigInfo struct {
	Sample Sample
	Name   string
}

type Contig struct {
	Sample   Sample
	Name     string
	Sequence []byte
}

func Open(path string) (*Archive, error)
func OpenReaderAt(r io.ReaderAt, size int64) (*Archive, error)
func OpenURL(ctx context.Context, url string, client *http.Client) (*Archive, error)
func OpenURLWithOptions(ctx context.Context, url string, options HTTPOptions) (*Archive, error)
func (a *Archive) Close() error
func (a *Archive) Samples() ([]Sample, error)
func (a *Archive) ReferenceSample() (Sample, error)
func (a *Archive) Contigs(sample Sample) ([]ContigInfo, error)
func (a *Archive) Contig(sample Sample, name string) (Contig, error)
func (a *Archive) IterateSample(sample Sample, yield func(Contig) error) error
func (a *Archive) IterateAll(yield func(Contig) error) error
```

`OpenReaderAt` does not take ownership of its reader; `Close` only closes resources opened by `Open`. Sample enumeration and iteration use archive order, which keeps the reference sample first. Returned names remain exactly as stored. A contig is always selected by separate sample and contig values, including when names collide between samples.

The callback iterators avoid forcing all decoded sequence data into memory and allow callers to stop by returning an error. The API may gain `context.Context` variants later only if decompression cancellation proves useful.

## Internal shape

The footer is parsed into an immutable index. Canonical reference and delta streams are sorted by numeric group ID and stream kind. Other streams are looked up by name. Both store ranges into one shared part table, keeping memory proportional to the number of streams and parts even when group IDs are sparse. Parts are fetched with `io.ReaderAt`, validating the metadata prefix and all bounds. Collection sample names are cached after first use. Contig-name/detail batches and segment packs will use bounded caches rather than whole-archive prefetching.

`OpenURL` supplies a range-backed `io.ReaderAt`. It additionally implements an
internal prefetch capability used only by remote archives: sequence descriptors
are resolved to archive parts, duplicate parts are removed, nearby ranges are
merged up to a bounded size, and independent requests are fetched concurrently.
The default policy downloads objects no larger than 16 MiB in full. For larger
range-backed objects, it also switches to a full request when one sample's
planned ranges cover at least 80% and the object fits the 64 MiB cache. All
range, cache, concurrency, and whole-object thresholds are configurable through
`HTTPOptions`.
Local files and arbitrary `OpenReaderAt` implementations retain demand-driven
reads and do not enter the prefetch path.

## Phases

1. **Open and identify — complete.** Parse and validate the footer, load `file_type_info`, reject non-v3 archives, lazily decode `collection-samples`, expose open/close, samples, and reference sample. Add toy-archive behavior tests, corruption cases, CLI cross-check, and open/list benchmarks.
2. **Contig catalogue — complete.** Decode v3 contig-name batches on demand; expose `Contigs`; test delta-encoded names, batch boundaries, duplicate names across samples, and corrupt zstd/collection data.
3. **Sequence primitives — complete.** Port v3 segment-group reference/delta decoding, DNA symbol conversion, reverse complement, and overlap assembly. Test generated fixtures against reference AGC output.
4. **Retrieval — complete.** Expose `Contig`, retaining full stored header while matching the upstream short-name rules explicitly. Add missing-name behavior and corruption coverage.
5. **Streaming iteration — complete.** Add one-sample and all-sample callback iteration with bounded working memory and deterministic archive order.
6. **Hardening and performance — complete for the initial reader.** Expand malformed-input/fuzz coverage, enforce allocation limits, race-test concurrent reads, and benchmark metadata, random contig lookup, and full traversal.
