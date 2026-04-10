package main

import (
	"fmt"
	"html"
	"io"
	"path/filepath"
	"strings"
	"time"
)

var head = `
<!DOCTYPE html>
<head>
<title>cmp-compress</title>
<meta http-equiv="Content-Type" content="text/html; charset=utf-8">
<style>
body            { font:16px/1.5em sans-serif; }
#cmp-compress   { font-family:monospace; }
h2              { }
table           { border-collapse:collapse; margin-left:3em; }
table +table    { margin-top:2em; }
caption         { text-align:left; padding:.4em .5em; margin-left:-3em; margin-bottom:-1px; font-weight:bold; background:#c4ff6e; }
td, th          { white-space:nowrap; padding:.3em .8em; text-align:right; }
td, th, caption { border:1px solid #333; }
td              { vertical-align:top; }
th              { text-align:left; background:#f5f5f5; }
.cmd            { width:20rem; text-align:left; }
nav             { display:none; border-bottom:2px solid #000; padding-bottom:.5em; position:relative; }
nav >a          { position:absolute; bottom:.2em; right:.2em; }
nav span        { display:inline-block; min-width:7em; }
nav >div        { display:flex; gap:.3em; margin-bottom:.5em; align-items:center; }
label           { white-space:nowrap; break-inside:avoid; margin-right:.4em; padding:.3em;
                 box-shadow:2px 2px #000; border-radius:2px; border:1px solid #666;
                 user-select:none; cursor:pointer; }
label:hover     { background:#eee; }
.on             { box-shadow:-1px -1px #000; background:#eee; }
input           { vertical-align:text-top; cursor:pointer; }
</style>
</head><body>
`[1:]

var tail = `
<script>
window.nav.style.display = 'block'

{
	let checks = window.show.querySelectorAll('input'),
		tables = document.querySelectorAll('table')
	window.show.addEventListener('click', (e) => {
		if (e.target.tagName !== 'INPUT')
			return
		e.target.parentNode.classList.toggle('on')
		let boxes = {},
			v     = false
		checks.forEach((elem) => boxes[elem.value] = elem.checked)
		tables.forEach((elem) => {
			elem.style.display = boxes[elem.dataset.tool] ? '' : 'none'
			v = v || boxes[elem.dataset.tool]
		})
		if (!v)
			tables.forEach((elem) => elem.style.display = '')
	})
}


{
	let checks = window.files.querySelectorAll('input'),
		divs   = document.querySelectorAll('#cmp-compress >div')
	window.files.addEventListener('click', (e) => {
		if (e.target.tagName !== 'INPUT')
			return
		e.target.parentNode.classList.toggle('on')
		let boxes = {},
			v     = false
		checks.forEach((elem) => boxes[elem.value] = elem.checked)
		divs.forEach((elem) => {
			elem.style.display = boxes[elem.id] ? '' : 'none'
			v = v || boxes[elem.id]
		})
		if (!v)
			divs.forEach((elem) => elem.style.display = '')
	})
}

// Make sure we keep the list after refresh in Firefox (which keeps form state).
document.querySelectorAll('input').forEach((elem) => {
	if (elem.checked) {
		elem.click()
		elem.parentNode.classList.toggle('on')
		elem.click()
	}
})

window.reverse.addEventListener('click', (e) => {
	e.preventDefault()
	document.querySelectorAll('tbody').forEach((t) => {
		let swap = t.dataset.swap
		t.dataset.swap = t.innerHTML
		t.innerHTML = swap
	})
})
</script>
</body></html>
`[1:]

func id(s string) string {
	ns := make([]rune, 0, len(s))
	for _, c := range s {
		c |= 0x20
		if (c >= 'a' && c <= 'z') || (len(ns) > 0 && ((c >= '0' && c <= '9') || c == '-' || c == '_')) {
			ns = append(ns, c)
		} else if len(ns) > 0 && ns[len(ns)-1] != '-' {
			ns = append(ns, '-')
		}
	}
	return string(ns)
}

func ashtml(out io.Writer, r []fileResult) {
	fmt.Println(head)
	fmt.Println("<nav id='nav'><a href='http://github.com/arp242/cmp-compress'>cmp-compress</a><div id='show'><span>Show only:</span>")
	for _, t := range r[0].Tools {
		fmt.Printf("<label><input type='checkbox' value=%q>%[1]s</label>\n", t.Tool)
	}
	fmt.Println(`</div><div id="files"><span>Files:</span>`)
	for _, f := range r {
		b := filepath.Base(f.File)
		fmt.Printf("<label><input type='checkbox' value=%q>%s</label>", id(b), b)
	}
	fmt.Println(`</div><div><span>&nbsp;</span><label id="reverse">Reverse table direction</label></div>`)
	fmt.Println(`</nav><div id="cmp-compress">`)

	for _, f := range r {
		// Show as 10.5M if it's larger than 10M, or just M if it's larger than
		// 100M. Otherwise K
		unit := byte('k')
		if f.Size > 1024*1024*100 {
			unit = 'n'
		} else if f.Size/3 > 1024*1024*10 {
			unit = 'm'
		}

		b := filepath.Base(f.File)
		fmt.Printf("\n<div id=%q><h2>%s (%s)</h2>\n", id(b), b, bytesize(f.Size, unit))

		for _, t := range f.Tools {
			var cmds, sizes, times, decompresses, mems, swap []string
			swap = append(swap, "<tr><th></th><th>size</th><th>time</th><th>decompress</th><th>mem</th></tr>")
			for i := range t.Compress {
				c, d := t.Compress[i], t.Decompress[i]

				var (
					sizediff int
					tdiff    time.Duration
				)
				if i > 0 {
					sizediff, tdiff = int(c.Size-t.Compress[i-1].Size), c.Time.Duration-t.Compress[i-1].Time.Duration
				}

				cmds = append(cmds, fmt.Sprintf("<th>%s</th>", strings.ReplaceAll(c.Flags, "-c -", "")))
				if i > 0 {
					sizes = append(sizes, fmt.Sprintf("<td>%s<br>%s<br><b>%3.1f×</b></td>",
						bytesize(c.Size, unit), bytesize(sizediff, unit^0x20), float64(f.Size)/float64(c.Size)))
					times = append(times, fmt.Sprintf("<td><b>%5.2fs</b><br>%+5.2fs<br>(cpu %.2f)</td>",
						c.Time.Seconds(), tdiff.Seconds(), c.Utime.Add(c.Stime).Seconds()))
				} else {
					sizes = append(sizes, fmt.Sprintf("<td>%s<br><br><b>%3.1f×</b></td>",
						bytesize(c.Size, unit), float64(f.Size)/float64(c.Size)))
					times = append(times, fmt.Sprintf("<td><b>%5.2fs</b><br><br>(cpu %.2f)</td>",
						c.Time.Seconds(), c.Utime.Add(c.Stime).Seconds()))
				}
				decompresses = append(decompresses, fmt.Sprintf("<td><b>%5.2fs</b><br>(cpu %.2f)</td>", d.Time.Seconds(), d.Utime.Add(d.Stime).Seconds()))
				mems = append(mems, fmt.Sprintf("<td>%s / %s</td>", bytesize(c.RSS, 'k'), bytesize(d.RSS, 'k')))
				swap = append(swap, cmds[i]+sizes[i]+times[i]+decompresses[i]+mems[i])
			}

			_ = swap
			fmt.Printf("<table data-tool=%q><caption>%s (%s)</caption><tbody data-swap='%s'>", t.Tool, t.Tool, t.Version,
				html.EscapeString("<tr>"+strings.Join(swap, "</tr>\n<tr>")+"</tr>"))
			fmt.Printf("<tr><th></th>%s</tr>\n", strings.Join(cmds, "\n"))
			fmt.Printf("<tr><th>size</th>%s</tr>\n", strings.Join(sizes, "\n"))
			fmt.Printf("<tr><th>time</th>%s</tr>\n", strings.Join(times, "\n"))
			fmt.Printf("<tr><th>decompress</th>%s</tr>\n", strings.Join(decompresses, "\n"))
			fmt.Printf("<tr><th>mem</th>%s</tr>\n", strings.Join(mems, "\n"))
			fmt.Println("</tbody></table>")
		}
		fmt.Println("</div>")
	}
	fmt.Println("</div>")
	fmt.Println(tail)
}
