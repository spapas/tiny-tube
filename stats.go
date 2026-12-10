package main

import (
	"encoding/csv"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"tiny-tube/store"
)

// Library statistics for the administration area. Numbers come from the
// metadata store plus one walk of VIDEO_DIR, so they match what is on disk:
//
//	VIDEO_DIR/<id>/meta.json          metadata (STORE=fs only)
//	VIDEO_DIR/<id>/original.<ext>     uploaded source
//	VIDEO_DIR/<id>/<published>/       HLS output: master playlist, renditions,
//	                                  segments, poster, storyboard
//	VIDEO_DIR/<id>/.hls-<random>/     leftover staging of an interrupted job
//
// Playlists are the only duration source; no FFmpeg probe runs per page view.
const (
	metaFileName       = "meta.json"
	metaTempPrefix     = ".meta-"
	hlsPrefix          = "hls-"
	hlsStagingPrefix   = ".hls-"
	masterPlaylistName = "master.m3u8"
	renditionPlaylist  = "index.m3u8"
	posterFileName     = "poster.jpg"
	storyboardFileName = "thumbnails.vtt"
	// legacyRoot marks HLS files written straight into the video directory by
	// versions that predate the published subdirectory.
	legacyRoot = "."

	statsTopRows      = 10
	statsMonthRows    = 12
	statsCategoryRows = 20
	statsPageSize     = 20

	bytesPerMiB = 1 << 20
	bytesPerGiB = 1 << 30
)

// fileKind classifies one file below a video directory for storage totals.
type fileKind int

const (
	kindOther fileKind = iota
	kindOriginal
	kindMeta
	kindPlaylist
	kindSegment
	kindImage
	kindTrack
	kindSubtitles
	kindUnusedHLS
	kindTemp
)

type videoStat struct {
	ID             string
	Title          string
	Category       string
	Status         string
	Created        string
	AccessList     string
	ListName       string
	Views          int64
	OriginalName   string
	OriginalBytes  int64
	HLSBytes       int64
	UnusedBytes    int64
	SubtitlesBytes int64
	MetaBytes      int64
	TempBytes      int64
	OtherBytes     int64
	TotalBytes     int64
	Files          int
	OriginalFiles  int
	MetaFiles      int
	HLSFiles       int
	PlaylistFiles  int
	SegmentFiles   int
	ImageFiles     int
	TrackFiles     int
	SubtitleFiles  int
	UnusedFiles    int
	TempFiles      int
	OtherFiles     int
	Segments       int
	Duration       float64
	Renditions     []string
	RenditionText  string
	FileDetail     string
	HasPoster      bool
	HasStoryboard  bool

	// publishedDir is the HLS directory below the video directory; "." covers
	// legacy conversions that wrote index.m3u8 at the video root.
	publishedDir string
}

type statBucket struct {
	Label string
	Count int
	Bytes int64
}

type libraryStats struct {
	Videos         []videoStat
	Rows           []videoStat
	TotalBytes     int64
	OriginalBytes  int64
	HLSBytes       int64
	UnusedBytes    int64
	SubtitlesBytes int64
	MetaBytes      int64
	TempBytes      int64
	OtherBytes     int64
	Files          int
	OriginalFiles  int
	MetaFiles      int
	HLSFiles       int
	PlaylistFiles  int
	SegmentFiles   int
	ImageFiles     int
	TrackFiles     int
	SubtitleFiles  int
	UnusedFiles    int
	TempFiles      int
	OtherFiles     int
	TotalDuration  float64
	AvgDuration    float64
	AvgBytes       int64
	TotalViews     int64
	AvgViews       int64
	NeverViewed    int
	Converted      int
	WithoutHLS     int
	FileDetail     string
	ByStatus       []statBucket
	ByContainer    []statBucket
	ByCategory     []statBucket
	ByList         []statBucket
	BySize         []statBucket
	ByMonth        []statBucket
	Renditions     []statBucket
	TopViewed      []videoStat
	Largest        []videoStat
}

// Rendition names match hlsRenditions; playback adds nothing else.
var statsRenditions = []string{"480p", "720p", "1080p"}

// Statuses shown in fixed order, matching statusLabel.
var statsStatuses = []string{"ready", "queued", "processing", "failed"}

var sizeBuckets = []struct {
	label string
	limit int64
}{
	{"< 100 MiB", 100 * bytesPerMiB},
	{"100–500 MiB", 500 * bytesPerMiB},
	{"500 MiB–1 GiB", bytesPerGiB},
	{"≥ 1 GiB", math.MaxInt64},
}

func (v *videoStat) addFile(parts []string, size int64) {
	v.Files++

	switch classifyVideoFile(parts, v.publishedDir) {
	case kindOriginal:
		v.OriginalBytes += size
		v.OriginalFiles++
	case kindMeta:
		v.MetaBytes += size
		v.MetaFiles++
	case kindSubtitles:
		v.SubtitlesBytes += size
		v.SubtitleFiles++
	case kindUnusedHLS:
		v.UnusedBytes += size
		v.UnusedFiles++
	case kindTemp:
		v.TempBytes += size
		v.TempFiles++
	case kindPlaylist:
		v.HLSBytes += size
		v.HLSFiles++
		v.PlaylistFiles++
	case kindSegment:
		v.HLSBytes += size
		v.HLSFiles++
		v.SegmentFiles++
	case kindImage:
		v.HLSBytes += size
		v.HLSFiles++
		v.ImageFiles++
	case kindTrack:
		v.HLSBytes += size
		v.HLSFiles++
		v.TrackFiles++
	default:
		v.OtherBytes += size
		v.OtherFiles++
	}

	// Files sitting directly in the published directory name the extras.
	direct := (len(parts) == 1 && v.publishedDir == legacyRoot) ||
		(len(parts) == 2 && parts[0] == v.publishedDir)
	if direct {
		switch parts[len(parts)-1] {
		case posterFileName:
			v.HasPoster = true
		case storyboardFileName:
			v.HasStoryboard = true
		}
	}
}

func classifyVideoFile(parts []string, published string) fileKind {
	top := parts[0]
	if strings.HasPrefix(top, hlsStagingPrefix) {
		return kindTemp
	}

	if len(parts) == 1 {
		switch {
		case top == metaFileName:
			return kindMeta
		case strings.HasPrefix(top, metaTempPrefix):
			return kindTemp
		case strings.HasPrefix(top, "original."):
			return kindOriginal
		case published == legacyRoot:
			return hlsKind(top)
		}
		return kindOther
	}
	if top == subtitleDir {
		return kindSubtitles
	}
	if top == published {
		return hlsKind(parts[len(parts)-1])
	}
	// A second hls-* directory is output no metadata points at: a stale
	// conversion from before published directories were replaced.
	if strings.HasPrefix(top, hlsPrefix) {
		return kindUnusedHLS
	}
	return kindOther
}

// hlsKind classifies one published HLS file by its extension.
func hlsKind(name string) fileKind {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".m3u8":
		return kindPlaylist
	case ".ts", ".m4s":
		return kindSegment
	case ".jpg", ".jpeg", ".png", ".webp", ".avif":
		return kindImage
	case ".vtt":
		return kindTrack
	}
	return kindOther
}

// scanLibraryStats walks VIDEO_DIR once. Files outside a known video directory
// (auth records, database, unrelated deployment files) are ignored.
func scanLibraryStats(root string, videos []store.Meta, listNames map[string]string) (libraryStats, error) {
	rows := make([]videoStat, len(videos))
	index := make(map[string]*videoStat, len(videos))
	for i, m := range videos {
		rows[i] = videoStat{
			ID: m.ID, Title: m.Title, Category: m.Category, Status: m.Status,
			Created: m.Created, AccessList: m.AccessList, ListName: listNames[m.AccessList],
			Views: m.Views, OriginalName: m.Original, publishedDir: hlsDir(m.HLS),
		}
		index[m.ID] = &rows[i]
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) < 2 {
			return nil
		}
		stat, ok := index[parts[0]]
		if !ok {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		stat.addFile(parts[1:], info.Size())
		return nil
	})
	if err != nil {
		return libraryStats{}, err
	}

	for i := range rows {
		dir := filepath.Join(root, rows[i].ID)
		rows[i].readHLS(dir, videos[i].HLS)
		rows[i].TotalBytes = rows[i].OriginalBytes + rows[i].HLSBytes + rows[i].UnusedBytes +
			rows[i].SubtitlesBytes + rows[i].MetaBytes + rows[i].TempBytes + rows[i].OtherBytes
		rows[i].FileDetail = rows[i].fileDetail()
	}
	return aggregateLibrary(rows, listNames), nil
}

// fileDetail summarizes the file counts by kind for the table. Tokens are
// extensions or short technical labels, so they need no translation.
func (v *videoStat) fileDetail() string {
	label := strings.TrimPrefix(filepath.Ext(v.OriginalName), ".")
	return describeFiles(label, v.OriginalFiles, v.MetaFiles, v.PlaylistFiles, v.SegmentFiles,
		v.ImageFiles, v.TrackFiles, v.SubtitleFiles, v.UnusedFiles, v.TempFiles, v.OtherFiles)
}

func describeFiles(originalLabel string, counts ...int) string {
	labels := []string{originalLabel, "meta", "m3u8", "ts", "img", "vtt", "sub", "old", "tmp", "other"}
	var parts []string
	for i, count := range counts {
		if count > 0 && labels[i] != "" {
			parts = append(parts, strconv.Itoa(count)+" "+labels[i])
		}
	}
	return strings.Join(parts, " · ")
}

// hlsDir names the top-level directory that holds the published output.
func hlsDir(hls string) string {
	if dir, _, found := strings.Cut(filepath.ToSlash(hls), "/"); found {
		return dir
	}
	if hls == "" {
		return ""
	}
	return legacyRoot
}

// readHLS learns renditions, duration and segment count from the published
// playlists. A missing or partial conversion leaves zero values. Videos
// converted before the master playlist existed point straight at a rendition.
func (v *videoStat) readHLS(dir, hls string) {
	target := filepath.Join(dir, filepath.FromSlash(hls))
	if hls == "" || !withinPath(dir, target) {
		return
	}
	switch filepath.Base(target) {
	case masterPlaylistName:
	case renditionPlaylist:
		v.Duration, v.Segments = playlistTotals(target)
		if name := filepath.Base(filepath.Dir(target)); name != filepath.Base(dir) {
			v.Renditions = []string{name}
			v.RenditionText = name
		}
		return
	default:
		return
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return
	}

	var playlists []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		playlists = append(playlists, line)
	}
	for _, ref := range playlists {
		if name := strings.SplitN(filepath.ToSlash(ref), "/", 2)[0]; name != ref {
			v.Renditions = append(v.Renditions, name)
		}
	}
	v.RenditionText = strings.Join(v.Renditions, ", ")
	// writeHLSMaster lists renditions smallest first; the last reference is the
	// highest quality and therefore the best duration and segment estimate.
	if len(playlists) == 0 {
		return
	}
	playlist := filepath.Join(filepath.Dir(target), filepath.FromSlash(playlists[len(playlists)-1]))
	if !withinPath(dir, playlist) {
		return
	}
	v.Duration, v.Segments = playlistTotals(playlist)
}

// playlistTotals sums EXTINF durations and counts segment references.
func playlistTotals(path string) (float64, int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	var duration float64
	var segments int
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			field, _, _ := strings.Cut(rest, ",")
			if seconds, err := strconv.ParseFloat(strings.TrimSpace(field), 64); err == nil && seconds > 0 {
				duration += seconds
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		segments++
	}
	return duration, segments
}

func aggregateLibrary(rows []videoStat, listNames map[string]string) libraryStats {
	out := libraryStats{Videos: rows}

	statuses := make(map[string]*statBucket)
	for _, status := range statsStatuses {
		statuses[status] = &statBucket{Label: status}
	}
	containers := make(map[string]*statBucket)
	categories := make(map[string]*statBucket)
	lists := make(map[string]*statBucket)
	sizes := make(map[string]*statBucket)
	months := make(map[string]*statBucket)
	renditions := make(map[string]*statBucket)
	for _, name := range statsRenditions {
		renditions[name] = &statBucket{Label: name}
	}

	for _, v := range rows {
		out.TotalBytes += v.TotalBytes
		out.OriginalBytes += v.OriginalBytes
		out.HLSBytes += v.HLSBytes
		out.UnusedBytes += v.UnusedBytes
		out.SubtitlesBytes += v.SubtitlesBytes
		out.MetaBytes += v.MetaBytes
		out.TempBytes += v.TempBytes
		out.OtherBytes += v.OtherBytes
		out.Files += v.Files
		out.OriginalFiles += v.OriginalFiles
		out.MetaFiles += v.MetaFiles
		out.HLSFiles += v.HLSFiles
		out.PlaylistFiles += v.PlaylistFiles
		out.SegmentFiles += v.SegmentFiles
		out.ImageFiles += v.ImageFiles
		out.TrackFiles += v.TrackFiles
		out.SubtitleFiles += v.SubtitleFiles
		out.UnusedFiles += v.UnusedFiles
		out.TempFiles += v.TempFiles
		out.OtherFiles += v.OtherFiles
		out.TotalDuration += v.Duration
		out.TotalViews += v.Views
		if v.Views == 0 {
			out.NeverViewed++
		}
		if v.HLSBytes > 0 {
			out.Converted++
			for _, name := range v.Renditions {
				addBucket(renditions, name, v.TotalBytes)
			}
		} else {
			out.WithoutHLS++
		}

		addBucket(statuses, v.Status, v.TotalBytes)
		addBucket(containers, containerLabel(v.OriginalName), v.TotalBytes)
		addBucket(categories, v.Category, v.TotalBytes)
		addBucket(lists, listLabel(v.AccessList, listNames), v.TotalBytes)
		addBucket(sizes, sizeBucketLabel(v.TotalBytes), v.TotalBytes)
		if month := createdMonth(v.Created); month != "" {
			addBucket(months, month, v.TotalBytes)
		}
	}

	if len(rows) > 0 {
		out.AvgBytes = out.TotalBytes / int64(len(rows))
		out.AvgDuration = out.TotalDuration / float64(len(rows))
		out.AvgViews = out.TotalViews / int64(len(rows))
	}
	out.FileDetail = describeFiles("orig", out.OriginalFiles, out.MetaFiles, out.PlaylistFiles,
		out.SegmentFiles, out.ImageFiles, out.TrackFiles, out.SubtitleFiles,
		out.UnusedFiles, out.TempFiles, out.OtherFiles)
	out.ByStatus = make([]statBucket, 0, len(statuses))
	for _, status := range statsStatuses {
		out.ByStatus = append(out.ByStatus, *statuses[status])
	}
	// Legacy rows with no recognized status still belong in the table.
	for label, bucket := range statuses {
		if bucket.Count > 0 && !slices.Contains(statsStatuses, label) {
			out.ByStatus = append(out.ByStatus, *bucket)
		}
	}
	out.ByContainer = sortedBuckets(containers, 0)
	out.ByCategory = sortedBuckets(categories, statsCategoryRows)
	out.ByList = sortedBuckets(lists, 0)
	out.BySize = sizeOrder(sizes)
	out.ByMonth = monthOrder(months, statsMonthRows)
	out.Renditions = make([]statBucket, 0, len(renditions))
	for _, name := range statsRenditions {
		out.Renditions = append(out.Renditions, *renditions[name])
	}

	viewed := make([]videoStat, 0, len(rows))
	for _, v := range rows {
		if v.Views > 0 {
			viewed = append(viewed, v)
		}
	}
	out.TopViewed = topRows(viewed, func(a, b videoStat) bool { return a.Views > b.Views })
	out.Largest = topRows(rows, func(a, b videoStat) bool { return a.TotalBytes > b.TotalBytes })
	return out
}

// paginateStats slices the per-video table for the requested page. The full
// list stays in Videos for the CSV export.
func paginateStats(stats *libraryStats, page int) store.VideoPage {
	total := len(stats.Videos)
	pages := (total + statsPageSize - 1) / statsPageSize
	if pages < 1 {
		pages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > pages {
		page = pages
	}
	from := min((page-1)*statsPageSize, total)
	to := min(from+statsPageSize, total)
	stats.Rows = stats.Videos[from:to]
	return store.VideoPage{Page: page, PageSize: statsPageSize, Matches: total}
}

func addBucket(buckets map[string]*statBucket, label string, size int64) {
	bucket, ok := buckets[label]
	if !ok {
		bucket = &statBucket{Label: label}
		buckets[label] = bucket
	}
	bucket.Count++
	bucket.Bytes += size
}

func sortedBuckets(buckets map[string]*statBucket, limit int) []statBucket {
	out := make([]statBucket, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, *bucket)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// sizeOrder keeps the declared size bands instead of sorting by bytes.
func sizeOrder(buckets map[string]*statBucket) []statBucket {
	out := make([]statBucket, 0, len(sizeBuckets))
	for _, band := range sizeBuckets {
		if bucket, ok := buckets[band.label]; ok {
			out = append(out, *bucket)
		}
	}
	return out
}

func monthOrder(buckets map[string]*statBucket, limit int) []statBucket {
	out := make([]statBucket, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, *bucket)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

func topRows(rows []videoStat, less func(a, b videoStat) bool) []videoStat {
	sorted := append([]videoStat(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool { return less(sorted[i], sorted[j]) })
	if len(sorted) > statsTopRows {
		sorted = sorted[:statsTopRows]
	}
	return sorted
}

func containerLabel(original string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(original)), ".")
}

func listLabel(id string, names map[string]string) string {
	if id == "" {
		return ""
	}
	if name := names[id]; name != "" {
		return name
	}
	return id
}

func createdMonth(created string) string {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02"} {
		if stamp, err := time.Parse(layout, created); err == nil {
			return stamp.Format("2006-01")
		}
	}
	return ""
}

func sizeBucketLabel(size int64) string {
	for _, band := range sizeBuckets {
		if size < band.limit {
			return band.label
		}
	}
	return sizeBuckets[len(sizeBuckets)-1].label
}

func (a *application) accessListNames() (map[string]string, error) {
	lists, err := a.fs.ListAccessLists()
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(lists))
	for _, list := range lists {
		names[list.ID] = list.Name
	}
	return names, nil
}

func (a *application) handleAdminStats(w http.ResponseWriter, r *http.Request) {
	data, err := a.adminData(r, "stats")
	if err != nil {
		a.serverError(w, "admin data", err)
		return
	}
	videos, err := a.fs.List("")
	if err != nil {
		a.serverError(w, "list videos", err)
		return
	}
	names, err := a.accessListNames()
	if err != nil {
		a.serverError(w, "list access lists", err)
		return
	}
	stats, err := scanLibraryStats(a.videoDir, videos, names)
	if err != nil {
		a.serverError(w, "scan statistics", err)
		return
	}
	page := 1
	if value, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && value > 0 {
		page = value
	}
	for key, value := range paginationData(r, paginateStats(&stats, page)) {
		data[key] = value
	}
	data["Stats"] = stats
	data["QuotaBytes"] = a.cfg.QuotaBytes
	// The SQLite store keeps metadata outside the video directories.
	if a.cfg.Store != "fs" {
		if info, err := os.Stat(a.cfg.DBPath); err == nil {
			data["DBPath"], data["DBBytes"] = a.cfg.DBPath, info.Size()
		}
	}
	a.renderPage(w, r, adminStatsTmpl, data)
}

func (a *application) handleAdminStatsCSV(w http.ResponseWriter, r *http.Request) {
	videos, err := a.fs.List("")
	if err != nil {
		a.serverError(w, "list videos", err)
		return
	}
	stats, err := scanLibraryStats(a.videoDir, videos, nil)
	if err != nil {
		a.serverError(w, "scan statistics", err)
		return
	}
	names, err := a.accessListNames()
	if err != nil {
		a.serverError(w, "list access lists", err)
		return
	}
	name := "tiny-tube-videos-" + time.Now().UTC().Format("20060102") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	// A BOM keeps Excel from mangling non-ASCII titles.
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	_ = cw.Write([]string{
		"id", "title", "category", "status", "created", "access_list", "access_list_name",
		"original", "original_bytes", "hls_bytes", "unused_bytes", "subtitles_bytes",
		"meta_bytes", "temp_bytes", "other_bytes", "total_bytes", "files",
		"original_files", "hls_files", "playlist_files", "segment_files", "image_files",
		"track_files", "subtitle_files", "unused_files", "temp_files", "other_files",
		"segments", "duration_seconds", "renditions", "poster", "storyboard", "views",
	})
	for _, v := range stats.Videos {
		_ = cw.Write([]string{
			v.ID, v.Title, v.Category, v.Status, v.Created, v.AccessList,
			names[v.AccessList], v.OriginalName,
			strconv.FormatInt(v.OriginalBytes, 10), strconv.FormatInt(v.HLSBytes, 10),
			strconv.FormatInt(v.UnusedBytes, 10), strconv.FormatInt(v.SubtitlesBytes, 10),
			strconv.FormatInt(v.MetaBytes, 10), strconv.FormatInt(v.TempBytes, 10),
			strconv.FormatInt(v.OtherBytes, 10), strconv.FormatInt(v.TotalBytes, 10),
			strconv.Itoa(v.Files), strconv.Itoa(v.OriginalFiles), strconv.Itoa(v.HLSFiles),
			strconv.Itoa(v.PlaylistFiles), strconv.Itoa(v.SegmentFiles),
			strconv.Itoa(v.ImageFiles), strconv.Itoa(v.TrackFiles),
			strconv.Itoa(v.SubtitleFiles), strconv.Itoa(v.UnusedFiles),
			strconv.Itoa(v.TempFiles), strconv.Itoa(v.OtherFiles),
			strconv.Itoa(v.Segments), strconv.FormatFloat(v.Duration, 'f', 3, 64),
			v.RenditionText, strconv.FormatBool(v.HasPoster),
			strconv.FormatBool(v.HasStoryboard), strconv.FormatInt(v.Views, 10),
		})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		slog.Warn("statistics csv", "err", err)
	}
}
