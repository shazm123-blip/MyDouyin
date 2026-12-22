// WKWebView's progressive WebM loader may read from byte zero on every
// seek. YouTube puts the video-only track's Cues before its first cluster.
// Use them to feed the same VP9 rendition to MediaSource by byte range.
public enum WebMSource {
    public static let script = #"""
    function webmIndex(head, total) {
      function uint(start, end) {
        let n = 0;
        for (let i = start; i < end; i++) n = n * 256 + head[i];
        if (!Number.isSafeInteger(n)) throw Error('WebM integer');
        return n;
      }
      function element(start, limit) {
        const idSize = Math.clz32(head[start]) - 23;
        const sizeAt = start + idSize;
        const sizeBytes = Math.clz32(head[sizeAt]) - 23;
        const data = sizeAt + sizeBytes;
        if (idSize > 4 || sizeBytes > 8 || data > limit) throw Error('WebM header');
        const id = uint(start, sizeAt);
        if (id === 0x18538067) return {id, start, data, end:limit};
        const size = (head[sizeAt] & (255 >> sizeBytes)) * 256 ** (sizeBytes-1)
                   + uint(sizeAt+1, data);
        if (data + size > limit) throw Error('Incomplete WebM index');
        return {id, start, data, end:data+size};
      }
      function* children(parent) {
        for (let at = parent.data; at < parent.end;) {
          const child = element(at, parent.end);
          yield child;
          at = child.end;
        }
      }
      const ebml = element(0, head.length);
      const segment = element(ebml.end, head.length);
      if (ebml.id !== 0x1a45dfa3 || segment.id !== 0x18538067) throw Error('Not WebM');
      let scale = 1000000;
      for (const entry of children(segment)) {
        if (entry.id === 0x1549a966) {
          for (const field of children(entry))
            if (field.id === 0x2ad7b1) scale = uint(field.data, field.end);
        }
        if (entry.id !== 0x1c53bb6b) continue;
        const cues = [];
        for (const point of children(entry)) {
          if (point.id !== 0xbb) continue;
          let time, offset;
          for (const field of children(point)) {
            if (field.id === 0xb3) time = uint(field.data, field.end) * scale / 1e9;
            if (field.id === 0xb7) for (const pos of children(field))
              if (pos.id === 0xf1) offset = segment.data + uint(pos.data, pos.end);
          }
          if (!(time >= 0 && offset >= entry.end && offset < total) ||
              (cues.length && (time <= cues.at(-1).time || offset <= cues.at(-1).offset)))
            throw Error('Invalid WebM cue');
          cues.push({time, offset});
        }
        if (cues.length) return {init:head.slice(0, entry.start), cues};
      }
      throw Error('No inline WebM cues');
    }

    function attachWebM(video, url) {
      const Source = window.ManagedMediaSource || window.MediaSource;
      const mime = 'video/webm; codecs="vp9"';
      let index, total, target = 0, origin = 0, generation = 0;
      let pending, objectURL, stopped = false, stalledAt = 0, retried = false;
      function detach() {
        generation++;
        pending?.abort();
        pending = null;
        if (objectURL) URL.revokeObjectURL(objectURL);
      }
      function progressive() {
        if (stopped) return;
        stopped = true;
        detach();
        video.src = url;
        video.play().catch(()=>{});
      }
      async function range(start, end) {
        pending = new AbortController();
        const res = await fetch(url, {headers:{Range:'bytes='+start+'-'+end}, signal:pending.signal});
        if (res.status !== 206) throw Error('WebM range');
        const size = Number(res.headers.get('Content-Range')?.split('/')[1]);
        if (!Number.isSafeInteger(size) || size <= start || (total && total !== size)) throw Error('WebM size');
        total = size;
        const bytes = new Uint8Array(await res.arrayBuffer());
        if (bytes.length !== Math.min(total,end+1)-start) throw Error('Short WebM range');
        return bytes;
      }
      // Each unbuffered jump gets its own timeline starting at a keyframe.
      // WebKit otherwise keeps waiting for frames in the gap from zero.
      function start() {
        detach();
        const job = generation;
        const cue = index.cues.findLast(c=>c.time <= target) || index.cues[0];
        origin = cue.time;
        let cursor = cue.offset;
        const source = new Source();
        let buffer;
        const fail = ()=>{ if (generation === job) progressive(); };
        function pump() {
          if (job !== generation || !buffer || buffer.updating || pending || source.readyState !== 'open') return;
          const ranges = buffer.buffered;
          const local = target-origin;
          if (ranges.length && ranges.start(0) < local-20) {
            buffer.remove(0, local-10);
            return;
          }
          if (cursor >= total) { source.endOfStream(); return; }
          if (ranges.length && ranges.end(ranges.length-1) > local+16) return;
          const read = ()=>range(cursor, cursor+1048575);
          read().catch(error=>{
            if (job !== generation) throw error;
            return read();
          }).then(bytes=>{
            if (job !== generation) return;
            pending = null;
            cursor += bytes.length;
            buffer.appendBuffer(bytes);
          }).catch(fail);
        }
        source.addEventListener('sourceopen', ()=>{
          if (job !== generation) return;
          try {
            buffer = source.addSourceBuffer(mime);
            buffer.timestampOffset = -origin;
            buffer.addEventListener('error', fail);
            buffer.addEventListener('updateend', pump);
            buffer.appendBuffer(index.init);
          } catch { fail(); }
        }, {once:true});
        objectURL = URL.createObjectURL(source);
        video.src = objectURL;
        video.play().catch(()=>{});
        return pump;
      }
      function makeHandle(fn) {
        fn.pause = () => {
          pending?.abort();
          pending = null;
          try { video.pause(); } catch {}
        };
        fn.detach = () => {
          stopped = true;
          detach();
          try { video.pause(); video.removeAttribute('src'); video.load(); } catch {}
        };
        return fn;
      }
      if (!Source?.isTypeSupported(mime)) { progressive(); return makeHandle(t=>t); }
      let pump;
      video.disableRemotePlayback = true;
      range(0, 262143).then(head=>{
        index = webmIndex(head, total);
        pump = start();
      }).catch(progressive);
      return makeHandle(t=>{
        if (stopped) return t;
        const jump = Math.abs(t-target) > 1;
        target = t;
        if (!index) return null;
        try {
          const local = t-origin;
          const ranges = video.buffered;
          let buffered = false;
          for (let i=0; i<ranges.length; i++)
            if (ranges.start(i) <= local+.05 && ranges.end(i) > local) buffered = true;
          if (jump) { stalledAt = 0; retried = false; }
          if (!video.seeking && video.readyState >= 2) stalledAt = 0;
          else if (!stalledAt) stalledAt = performance.now();
          const retry = !retried && stalledAt && performance.now()-stalledAt > 6500;
          if ((jump && !buffered) || retry) {
            if (retry) retried = true;
            stalledAt = 0;
            pump = start();
            return null;
          }
          pump();
          return buffered ? local : null;
        } catch { progressive(); return t; }
      });
    }
    """#
}
