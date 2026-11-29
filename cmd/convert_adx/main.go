// convert_adx — decode every extracted ADX (songs, voices) to WAV or MP3 through
// ffmpeg, mirroring the folder tree.
//
// WAV is 16-bit PCM, which is lossless for ADX (it decodes to 16-bit samples). MP3 is
// for listening only.
//
//	go run ./cmd/convert_adx                                   # data/extracted/audio -> data/converted/audio/wav
//	go run ./cmd/convert_adx -mp3 -src data/extracted/audio/song   # songs -> data/converted/audio/mp3/song
//
// Needs ffmpeg on PATH.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	imasout "github.com/Keropon/akemasu-tools/pkg/out"
)

func main() {
	root := imasout.Dir("audio")
	src := flag.String("src", root, "folder to search for .adx (under "+root+")")
	mp3 := flag.Bool("mp3", false, "encode MP3 instead of WAV")
	bitrate := flag.Int("bitrate", 320, "MP3 bitrate in kbps")
	jobs := flag.Int("j", max(1, runtime.NumCPU()/2), "parallel ffmpeg jobs")
	flag.Parse()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		log.Fatal("needs ffmpeg on PATH: https://ffmpeg.org/download.html")
	}

	ext, args := ".wav", []string{"-c:a", "pcm_s16le"}
	if *mp3 {
		// whole 1152-sample frames: newer ffmpeg otherwise hands LAME the ADX decoder's odd-sized ones
		ext, args = ".mp3", []string{"-af", "asetnsamples=n=1152:p=0", "-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", *bitrate)}
	}
	dst := imasout.Conv("audio", ext[1:])

	var files []string
	err := filepath.WalkDir(*src, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".adx") {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d ADX files, %d jobs -> %s\n", len(files), *jobs, dst)

	start := time.Now()
	var failed atomic.Int32
	ch := make(chan string)
	var wg sync.WaitGroup
	for range *jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for in := range ch {
				rel, err := filepath.Rel(root, in)
				if err != nil || strings.HasPrefix(rel, "..") {
					rel = filepath.Base(in)
				}
				out := filepath.Join(dst, strings.TrimSuffix(rel, filepath.Ext(rel))+ext)
				os.MkdirAll(filepath.Dir(out), 0o755)
				cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y", "-i", in}, append(args, out)...)...)
				if b, err := cmd.CombinedOutput(); err != nil {
					failed.Add(1)
					fmt.Fprintf(os.Stderr, "%s: %v %s\n", in, err, b)
				}
			}
		}()
	}
	for _, f := range files {
		ch <- f
	}
	close(ch)
	wg.Wait()
	fmt.Printf("done: %d converted, %d failed, %s\n", len(files)-int(failed.Load()), failed.Load(), time.Since(start).Round(time.Second))
	if failed.Load() > 0 {
		os.Exit(1)
	}
}
