package main

import (
	"fmt"
	"io"
	"strings"

	"zgo.at/zli"
)

func bytesize[T ~int | ~int64](b T, unit byte) string {
	p := "%"
	if unit&0x20 == 0 {
		p, unit = "%+", unit^0x20
	}
	switch unit {
	case 'm':
		return fmt.Sprintf(p+".1fM", float64(b)/1024/1024)
	case 'n':
		return fmt.Sprintf(p+"dM", b/1024/1024)
	case 'k':
		fallthrough
	default:
		return fmt.Sprintf(p+"dK", b/1024)
	}
}

func astext(out io.Writer, r []fileResult) {
	zli.WantColor = true
	for _, f := range r {
		// Show as 10.5M if it's larger than 10M, or just M if it's larger than
		// 100M. Otherwise K
		unit := byte('k')
		if f.Size > 1024*1024*100 {
			unit = 'n'
		} else if f.Size/3 > 1024*1024*10 {
			unit = 'm'
		}

		fmt.Fprintf(out, "%s (%s)\n", zli.Colorize(f.File, zli.Bold), bytesize(f.Size, unit))
		for _, t := range f.Tools {
			fmt.Fprintf(out, "  %s (%s)\n", zli.Colorize(t.Command, zli.Bold), t.Version)
			for i := range t.Compress {
				c, d := t.Compress[i], t.Decompress[i]
				fmt.Fprintf(out, "    %-30s → ", strings.ReplaceAll(c.Flags, "-c -", ""))

				fmt.Fprintf(out, "size=%6s (%2.0f%%) │ time=%5.2fs (cpu=%5.2fs) │ decompress=%5.2fs (cpu=%5.2fs) │ mem=%5s / %5s\n",
					bytesize(c.Size, unit),
					float64(c.Size)/float64(f.Size)*100,
					c.Time.Seconds(), c.Utime.Add(c.Stime).Seconds(),
					d.Time.Seconds(), d.Utime.Add(d.Stime).Seconds(),
					bytesize(c.RSS, 'k'), bytesize(d.RSS, 'k'))
			}
		}
	}
}
