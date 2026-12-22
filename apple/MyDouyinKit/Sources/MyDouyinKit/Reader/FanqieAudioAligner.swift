import Accelerate
import AVFoundation
import Foundation

/// Speech-rate-invariant audio-to-paragraph aligner for Fanqie whole-chapter AI narration.
///
/// Decodes the chapter audio into a 20ms RMS energy envelope (~0.5s for an 8-minute chapter
/// on Apple Silicon), locates silence valleys between clauses and paragraphs (with local
/// adaptive fallback for BGM/music voices), excludes silent punctuation-only divider lines,
/// and uses Viterbi dynamic programming with spoken-syllable + internal-gap modeling to snap
/// each paragraph boundary to the exact spoken silence gap in the audio.
public enum FanqieAudioAligner {
    public struct TextWeight: Sendable, Equatable {
        public let spoken: Double
        public let pause: Double
        public let strongBreaks: Int
        public let softBreaks: Int
        public let hasSpoken: Bool

        public init(
            spoken: Double,
            pause: Double,
            strongBreaks: Int = 0,
            softBreaks: Int = 0,
            hasSpoken: Bool = true
        ) {
            self.spoken = spoken
            self.pause = pause
            self.strongBreaks = strongBreaks
            self.softBreaks = softBreaks
            self.hasSpoken = hasSpoken
        }
    }

    /// Returns true if `raw` contains at least one actually spoken character (CJK, kana,
    /// hangul, letter, or digit). Pure punctuation/divider paragraphs like `"……"`,
    /// `"“……”"`, `"！？"`, `"——"`, `"......"`, `"。。"`, `"***"` return `false`.
    public static func hasSpokenContent(_ raw: String) -> Bool {
        for sc in raw.unicodeScalars {
            if isSpokenScalar(sc) { return true }
        }
        return false
    }

    /// Phonetic spoken-syllable weight and internal punctuation-pause weight for a text span.
    /// Silent quotation marks and brackets contribute zero weight so dialogue does not skew pacing.
    /// Multi-digit numbers and English acronyms are weighted by approximate Chinese spoken syllables.
    public static func textWeight(_ raw: String) -> TextWeight {
        let scalars = Array(raw.unicodeScalars)
        var spoken = 0.0
        var pause = 0.0
        var strongBreaks = 0
        var softBreaks = 0
        var hasSpoken = false
        var prevPause = false

        var i = 0
        while i < scalars.count {
            let sc = scalars[i]
            if CharacterSet.whitespacesAndNewlines.contains(sc) {
                i += 1
                continue
            }
            if silentPunctuation.contains(sc) {
                i += 1
                continue
            }

            // Contiguous digits (including decimal numbers like 107.7)
            if isASCIIDigit(sc) {
                hasSpoken = true
                prevPause = false
                var end = i + 1
                var hasDot = false
                while end < scalars.count {
                    let next = scalars[end]
                    if isASCIIDigit(next) {
                        end += 1
                    } else if next == ".", !hasDot, end + 1 < scalars.count, isASCIIDigit(scalars[end + 1]) {
                        hasDot = true
                        end += 1
                    } else {
                        break
                    }
                }
                let token = String(String.UnicodeScalarView(scalars[i..<end]))
                spoken += spokenNumberWeight(token)
                i = end
                continue
            }

            // Contiguous ASCII letters (acronyms like AM/HP/VIP vs words)
            if isASCIILetter(sc) {
                hasSpoken = true
                prevPause = false
                var end = i + 1
                var allUpper = isASCIIUpper(sc)
                while end < scalars.count && isASCIILetter(scalars[end]) {
                    if !isASCIIUpper(scalars[end]) { allUpper = false }
                    end += 1
                }
                let len = end - i
                if allUpper && len <= 4 {
                    spoken += Double(len) * 0.95
                } else {
                    spoken += max(1.0, Double(len) * 0.38)
                }
                i = end
                continue
            }

            if strongPausePunctuation.contains(sc) {
                if !prevPause {
                    pause += 2.4
                    strongBreaks += 1
                    prevPause = true
                }
                i += 1
                continue
            }
            if softPausePunctuation.contains(sc) {
                if !prevPause {
                    let isColon = sc == "：" || sc == ":"
                    pause += isColon ? 1.8 : 1.3
                    softBreaks += 1
                    prevPause = true
                }
                i += 1
                continue
            }

            let v = sc.value
            if isCJKScalar(v) {
                hasSpoken = true
                prevPause = false
                spoken += 1.0
            } else if CharacterSet.letters.contains(sc) || CharacterSet.decimalDigits.contains(sc) {
                hasSpoken = true
                prevPause = false
                spoken += 0.6
            }
            // Non-spoken symbols/ornaments (★, ◆, ~, *, -, =, etc.) contribute zero spoken weight.
            i += 1
        }

        // Trailing sentence-ending punctuation is followed by an inter-paragraph gap,
        // not an intra-paragraph pause; discount one trailing strong break.
        let internalStrong = max(0, strongBreaks - (prevPause && strongBreaks > 0 ? 1 : 0))
        return TextWeight(
            spoken: hasSpoken ? max(1.0, spoken) : 0.0,
            pause: hasSpoken ? pause : 0.0,
            strongBreaks: internalStrong,
            softBreaks: softBreaks,
            hasSpoken: hasSpoken
        )
    }

    /// Returns true when the chapter's first speakable paragraph already repeats `chapterTitle`.
    public static func titleIncludedInFirstParagraph(chapterTitle: String, paragraphs: [String]) -> Bool {
        let normTitle = normalizedComparisonKey(chapterTitle)
        guard !normTitle.isEmpty else { return true }
        guard let first = paragraphs.first(where: { hasSpokenContent($0) }) else {
            return true
        }
        let normFirst = normalizedComparisonKey(first)
        return normFirst.hasPrefix(normTitle) || normTitle.hasPrefix(normFirst)
    }

    /// Decodes a local audio file into a mono 20ms RMS amplitude envelope.
    /// Tries 16kHz mono PCM first for speed and falls back to native track PCM format
    /// if a codec/platform rejects resampling.
    public static func extractRMSBins(from fileURL: URL, binMs: Int = 20) async throws -> [Float] {
        let asset = AVURLAsset(url: fileURL)
        let tracks = try await asset.loadTracks(withMediaType: .audio)
        guard let track = tracks.first else { return [] }

        if let fast = try readRMSBins(asset: asset, track: track, binMs: binMs, targetSampleRate: 16_000, mono: true),
           fast.count >= 25 {
            return fast
        }
        return try readRMSBins(asset: asset, track: track, binMs: binMs, targetSampleRate: nil, mono: false) ?? []
    }

    private static func readRMSBins(
        asset: AVURLAsset,
        track: AVAssetTrack,
        binMs: Int,
        targetSampleRate: Int?,
        mono: Bool
    ) throws -> [Float]? {
        let reader = try AVAssetReader(asset: asset)
        var settings: [String: Any] = [
            AVFormatIDKey: kAudioFormatLinearPCM,
            AVLinearPCMBitDepthKey: 32,
            AVLinearPCMIsFloatKey: true,
            AVLinearPCMIsNonInterleaved: false,
        ]
        if let targetSampleRate {
            settings[AVSampleRateKey] = targetSampleRate
        }
        if mono {
            settings[AVNumberOfChannelsKey] = 1
        }
        let output = AVAssetReaderTrackOutput(track: track, outputSettings: settings)
        output.alwaysCopiesSampleData = false
        guard reader.canAdd(output) else { return nil }
        reader.add(output)
        guard reader.startReading() else { return nil }

        var sampleRate = Double(targetSampleRate ?? 0)
        var channels = mono ? 1 : 0
        var binSamples = targetSampleRate.map { max(160, $0 * binMs / 1000) } ?? 0

        var bins: [Float] = []
        bins.reserveCapacity(16_384)
        var carry: [Float] = []

        while let sampleBuffer = output.copyNextSampleBuffer() {
            if Task.isCancelled {
                reader.cancelReading()
                throw CancellationError()
            }
            if binSamples <= 0 || channels <= 0 {
                if let fmt = CMSampleBufferGetFormatDescription(sampleBuffer),
                   let asbd = CMAudioFormatDescriptionGetStreamBasicDescription(fmt)?.pointee {
                    sampleRate = asbd.mSampleRate > 0 ? asbd.mSampleRate : 48_000
                    channels = max(1, Int(asbd.mChannelsPerFrame))
                } else {
                    sampleRate = 48_000
                    channels = 1
                }
                binSamples = max(160, Int((sampleRate * Double(binMs) / 1000.0).rounded()))
                carry.reserveCapacity(binSamples * 4)
            }
            guard let block = CMSampleBufferGetDataBuffer(sampleBuffer) else { continue }
            var length = 0
            var ptr: UnsafeMutablePointer<Int8>?
            let status = CMBlockBufferGetDataPointer(
                block,
                atOffset: 0,
                lengthAtOffsetOut: nil,
                totalLengthOut: &length,
                dataPointerOut: &ptr
            )
            guard status == kCMBlockBufferNoErr, let ptr, length >= MemoryLayout<Float>.size else { continue }
            let count = length / MemoryLayout<Float>.size
            let floats = UnsafeBufferPointer(
                start: UnsafeRawPointer(ptr).assumingMemoryBound(to: Float.self),
                count: count
            )
            if channels <= 1 {
                carry.append(contentsOf: floats)
            } else {
                let frameCount = count / channels
                let inv = 1.0 / Float(channels)
                carry.reserveCapacity(carry.count + frameCount)
                for f in 0..<frameCount {
                    var sum: Float = 0
                    let base = f * channels
                    for c in 0..<channels {
                        sum += floats[base + c]
                    }
                    carry.append(sum * inv)
                }
            }
            var offset = 0
            while offset + binSamples <= carry.count {
                var rms: Float = 0
                carry.withUnsafeBufferPointer { buf in
                    guard let base = buf.baseAddress else { return }
                    vDSP_rmsqv(base + offset, 1, &rms, vDSP_Length(binSamples))
                }
                bins.append(rms)
                offset += binSamples
            }
            if offset > 0 {
                carry.removeFirst(offset)
            }
        }
        return bins
    }

    /// Aligns `paragraphs` (with optional spoken `chapterTitle`) to a local audio file.
    public static func alignFile(
        fileURL: URL,
        chapterTitle: String,
        paragraphs: [String],
        binMs: Int = 20
    ) async throws -> [Int: Int64]? {
        let bins = try await extractRMSBins(from: fileURL, binMs: binMs)
        return align(chapterTitle: chapterTitle, paragraphs: paragraphs, binRMS: bins, binMs: binMs)
    }

    /// Aligns truly-spoken paragraphs to silence valleys in `binRMS`.
    /// Pure punctuation/divider paragraphs (e.g. `"……"`, `"——"`, `"！？"`) are skipped so they
    /// never steal spoken audio from adjacent paragraphs.
    /// Returns a map from paragraph index to exact audio start timestamp in milliseconds,
    /// or `nil` when the audio lacks enough distinct silence boundaries.
    public static func align(
        chapterTitle: String,
        paragraphs: [String],
        binRMS: [Float],
        binMs: Int = 20
    ) -> [Int: Int64]? {
        guard binRMS.count >= 50, binMs > 0 else { return nil }

        var speakable: [(index: Int, weight: TextWeight)] = []
        speakable.reserveCapacity(paragraphs.count)
        for (idx, raw) in paragraphs.enumerated() {
            let norm = FanqieAudioTimeline.normalizeText(raw)
            guard !norm.isEmpty else { continue }
            let w = textWeight(norm)
            guard w.hasSpoken else { continue }
            speakable.append((index: idx, weight: w))
        }
        guard speakable.count >= 2 else { return nil }

        let sorted = binRMS.sorted()
        let p10 = sorted[binRMS.count / 10]
        let p50 = sorted[binRMS.count / 2]
        guard p50 > 0.002 else { return nil }

        let globalThreshold = max(Float(0.0025), min(p50 * 0.20, p10 * 3.0 + 0.002))
        var silent = buildSilenceMask(binRMS: binRMS, globalThreshold: globalThreshold, adaptiveLocal: false)

        // If loud background music suppresses global silence detection, switch to local adaptive
        // valley detection so speech pauses against BGM remain visible.
        let initialCheck = extractCandidates(silent: silent, binMs: binMs, minGapMs: 120)
        if initialCheck.candidates.count <= speakable.count + 2 {
            let adaptiveSilent = buildSilenceMask(binRMS: binRMS, globalThreshold: globalThreshold, adaptiveLocal: true)
            let adaptiveCheck = extractCandidates(silent: adaptiveSilent, binMs: binMs, minGapMs: 100)
            if adaptiveCheck.candidates.count > initialCheck.candidates.count {
                silent = adaptiveSilent
            }
        }

        // Adapt minGapMs so rapid 120ms dialogue pauses are included while keeping DP candidate
        // count bounded on very long 15-25 minute chapters.
        let targetMinGap = [120, 140, 160, 200, 240]
        var extracted = extractCandidates(silent: silent, binMs: binMs, minGapMs: 120)
        for gapMs in targetMinGap {
            let attempt = extractCandidates(silent: silent, binMs: binMs, minGapMs: gapMs)
            if attempt.candidates.count <= speakable.count + 2 {
                break
            }
            extracted = attempt
            if attempt.candidates.count <= max(520, speakable.count * 5) {
                break
            }
        }
        if extracted.candidates.count <= speakable.count + 2 {
            extracted = extractCandidates(silent: silent, binMs: binMs, minGapMs: 80)
        }

        let firstSpeechBin = extracted.firstSpeechBin
        let lastSpeechBin = extracted.lastSpeechBin
        let candidates = extracted.candidates
        guard lastSpeechBin - firstSpeechBin >= 25, candidates.count > speakable.count else { return nil }

        var speechPrefix = [Double](repeating: 0, count: silent.count + 1)
        let binMsDouble = Double(binMs)
        for i in 0..<silent.count {
            speechPrefix[i + 1] = speechPrefix[i] + (silent[i] ? 0.0 : binMsDouble)
        }

        let normTitle = FanqieAudioTimeline.normalizeText(chapterTitle)
        let titleWeight = textWeight(normTitle)
        let tryWithTitle = titleWeight.hasSpoken && !titleIncludedInFirstParagraph(chapterTitle: normTitle, paragraphs: paragraphs)

        let bodyBlocks = speakable.map {
            Block(
                paraIndex: $0.index,
                spoken: $0.weight.spoken,
                pause: $0.weight.pause,
                internalStrongBreaks: $0.weight.strongBreaks,
                internalSoftBreaks: $0.weight.softBreaks
            )
        }
        let bodyResult = runViterbi(
            blocks: bodyBlocks,
            candidates: candidates,
            speechPrefix: speechPrefix,
            firstSpeechBin: firstSpeechBin,
            lastSpeechBin: lastSpeechBin
        )

        var chosen = bodyResult
        if tryWithTitle {
            let withTitleBlocks = [
                Block(
                    paraIndex: nil,
                    spoken: titleWeight.spoken,
                    pause: titleWeight.pause,
                    internalStrongBreaks: max(1, titleWeight.strongBreaks),
                    internalSoftBreaks: max(1, titleWeight.softBreaks)
                ),
            ] + bodyBlocks
            if let titleResult = runViterbi(
                blocks: withTitleBlocks,
                candidates: candidates,
                speechPrefix: speechPrefix,
                firstSpeechBin: firstSpeechBin,
                lastSpeechBin: lastSpeechBin
            ) {
                if let body = bodyResult {
                    let titleAvg = titleResult.cost / Double(withTitleBlocks.count) - 0.15
                    let bodyAvg = body.cost / Double(bodyBlocks.count)
                    if titleAvg <= bodyAvg {
                        chosen = titleResult
                    }
                } else {
                    chosen = titleResult
                }
            }
        }

        return chosen?.paraStartMs
    }

    // MARK: - Silence & Candidate Extraction

    private static func buildSilenceMask(
        binRMS: [Float],
        globalThreshold: Float,
        adaptiveLocal: Bool
    ) -> [Bool] {
        var silent = [Bool](repeating: false, count: binRMS.count)
        if !adaptiveLocal {
            for i in 0..<binRMS.count {
                silent[i] = binRMS[i] < globalThreshold
            }
        } else {
            // 2-second blocks (100 bins) compute local BGM floor & local speech median so pauses
            // during background music still register cleanly as silence valleys.
            let window = 100
            let blockCount = (binRMS.count + window - 1) / window
            var localThresh = [Float](repeating: globalThreshold, count: blockCount)
            for b in 0..<blockCount {
                let lo = max(0, b * window - window / 2)
                let hi = min(binRMS.count, (b + 1) * window + window / 2)
                var slice = Array(binRMS[lo..<hi])
                slice.sort()
                let floorVal = slice[slice.count * 12 / 100]
                let speechVal = slice[slice.count * 72 / 100]
                let adaptive = max(floorVal * 1.65, speechVal * 0.16)
                localThresh[b] = max(globalThreshold, min(speechVal * 0.35, adaptive))
            }
            for i in 0..<binRMS.count {
                silent[i] = binRMS[i] < localThresh[i / window]
            }
        }
        // Smooth single-bin 20ms clicks inside quiet pauses so silence gaps stay intact.
        if silent.count >= 3 {
            let clickLimit = globalThreshold * 2.5
            for i in 1..<(silent.count - 1) where !silent[i] && silent[i - 1] && silent[i + 1] && binRMS[i] < clickLimit {
                silent[i] = true
            }
        }
        return silent
    }

    private struct ExtractedCandidates {
        let firstSpeechBin: Int
        let lastSpeechBin: Int
        let candidates: [Candidate]
    }

    private static func extractCandidates(
        silent: [Bool],
        binMs: Int,
        minGapMs: Int
    ) -> ExtractedCandidates {
        var firstSpeechBin = 0
        while firstSpeechBin < silent.count && silent[firstSpeechBin] { firstSpeechBin += 1 }
        var lastSpeechBin = silent.count
        while lastSpeechBin > firstSpeechBin && silent[lastSpeechBin - 1] { lastSpeechBin -= 1 }
        guard lastSpeechBin > firstSpeechBin else {
            return ExtractedCandidates(firstSpeechBin: firstSpeechBin, lastSpeechBin: lastSpeechBin, candidates: [])
        }
        var candidates: [Candidate] = [
            Candidate(bin: firstSpeechBin, ms: Int64(firstSpeechBin * binMs), gapMs: 1000),
        ]
        var inGap = false
        var gapStart = 0
        let minGapBins = max(1, minGapMs / binMs)
        for i in firstSpeechBin..<lastSpeechBin {
            if silent[i] {
                if !inGap {
                    inGap = true
                    gapStart = i
                }
            } else if inGap {
                let len = i - gapStart
                if len >= minGapBins {
                    candidates.append(Candidate(bin: i, ms: Int64(i * binMs), gapMs: Int64(len * binMs)))
                }
                inGap = false
            }
        }
        candidates.append(Candidate(bin: lastSpeechBin, ms: Int64(lastSpeechBin * binMs), gapMs: 1000))
        return ExtractedCandidates(firstSpeechBin: firstSpeechBin, lastSpeechBin: lastSpeechBin, candidates: candidates)
    }

    // MARK: - Viterbi DP

    private struct Candidate {
        let bin: Int
        let ms: Int64
        let gapMs: Int64
    }

    private struct Block {
        let paraIndex: Int?
        let spoken: Double
        let pause: Double
        let internalStrongBreaks: Int
        let internalSoftBreaks: Int

        /// Effective speech-only unit weight incorporating phrase-final lengthening on short paragraphs.
        var speechUnits: Double {
            spoken + 1.15
        }
    }

    private struct AlignmentResult {
        let paraStartMs: [Int: Int64]
        let cost: Double
    }

    private static func runViterbi(
        blocks: [Block],
        candidates: [Candidate],
        speechPrefix: [Double],
        firstSpeechBin: Int,
        lastSpeechBin: Int
    ) -> AlignmentResult? {
        let blockCount = blocks.count
        let candCount = candidates.count
        guard blockCount >= 2, candCount > blockCount else { return nil }

        let totalSpeechMs = max(1.0, speechPrefix[lastSpeechBin] - speechPrefix[firstSpeechBin])
        let totalUnits = blocks.reduce(0.0) { $0 + $1.speechUnits }
        let msPerUnit = totalSpeechMs / max(1.0, totalUnits)
        guard msPerUnit >= 45, msPerUnit <= 700 else { return nil }

        var cumExp = [Double](repeating: 0, count: blockCount + 1)
        for b in 0..<blockCount {
            cumExp[b + 1] = cumExp[b] + blocks[b].speechUnits * msPerUnit
        }

        let inf = 1e18
        let strideLen = candCount
        var dp = [Double](repeating: inf, count: (blockCount + 1) * strideLen)
        var prevIdx = [Int](repeating: -1, count: (blockCount + 1) * strideLen)
        dp[0] = 0

        let maxDrift = max(35_000.0, totalSpeechMs * 0.34)
        let driftScale = max(5_000.0, totalSpeechMs * 0.10)
        let baseSpeechOffset = speechPrefix[firstSpeechBin]

        for b in 0..<blockCount {
            let block = blocks[b]
            let expSpeech = block.speechUnits * msPerUnit
            let targetEnd = cumExp[b + 1]
            let durationWeight = 8.0 + min(24.0, block.spoken * 0.35)
            let maxBlockSpeech = expSpeech * 3.6 + 2_800.0
            let minBlockSpeech = expSpeech * 0.20 - 600.0
            let minK = b + 1
            let maxJ = candCount - (blockCount - b)
            let maxAllowedLongInternalGaps = block.internalStrongBreaks
            let maxAllowedMediumInternalGaps = block.internalStrongBreaks + block.internalSoftBreaks

            let rowOffset = b * strideLen
            let nextRowOffset = (b + 1) * strideLen
            for j in b..<maxJ {
                let baseCost = dp[rowOffset + j]
                if baseCost >= inf * 0.5 { continue }
                let startSpeech = speechPrefix[candidates[j].bin]
                let kStart = max(j + 1, minK)
                var longInternalGaps = 0
                var mediumInternalGaps = 0

                for k in kStart..<candCount {
                    if k > j + 1 {
                        let swallowedGap = candidates[k - 1].gapMs
                        if swallowedGap >= 500 {
                            longInternalGaps += 1
                            mediumInternalGaps += 1
                        } else if swallowedGap >= 360 {
                            mediumInternalGaps += 1
                        }
                    }

                    let endSpeech = speechPrefix[candidates[k].bin]
                    let cumSpeech = endSpeech - baseSpeechOffset
                    if cumSpeech > targetEnd + maxDrift { break }
                    if cumSpeech < targetEnd - maxDrift && k < candCount - 1 { continue }

                    let actSpeech = max(20.0, endSpeech - startSpeech)
                    if actSpeech > maxBlockSpeech { break }
                    if actSpeech < minBlockSpeech && k < candCount - 1 { continue }

                    let ratio = log(actSpeech / max(120.0, expSpeech))
                    let durCost = ratio * ratio * durationWeight
                    let drift = (cumSpeech - targetEnd) / driftScale

                    // Penalize swallowing large paragraph-sized silence gaps inside a paragraph
                    // that has no matching internal punctuation (e.g. stat panels, short lines).
                    var internalGapPenalty = 0.0
                    let excessLong = longInternalGaps - maxAllowedLongInternalGaps
                    if excessLong > 0 {
                        internalGapPenalty += Double(excessLong) * 1.4
                    }
                    let excessMed = mediumInternalGaps - maxAllowedMediumInternalGaps
                    if excessMed > 0 {
                        internalGapPenalty += Double(excessMed) * 0.5
                    }

                    let gapMs = Double(candidates[k].gapMs)
                    let gapBonus: Double
                    if k == candCount - 1 {
                        gapBonus = 0
                    } else if gapMs >= 580 {
                        gapBonus = -1.7
                    } else if gapMs >= 460 {
                        gapBonus = -0.9
                    } else if gapMs >= 340 {
                        gapBonus = -0.25
                    } else if gapMs >= 220 {
                        gapBonus = 0.55
                    } else {
                        gapBonus = 1.45
                    }

                    let totalCost = baseCost + durCost + drift * drift * 0.55 + internalGapPenalty + gapBonus
                    let nextSlot = nextRowOffset + k
                    if totalCost < dp[nextSlot] {
                        dp[nextSlot] = totalCost
                        prevIdx[nextSlot] = j
                    }
                }
            }
        }

        let finalCost = dp[blockCount * strideLen + (candCount - 1)]
        guard finalCost < inf * 0.5 else { return nil }

        var boundary = [Int](repeating: 0, count: blockCount + 1)
        var cur = candCount - 1
        for b in stride(from: blockCount, through: 1, by: -1) {
            boundary[b] = cur
            cur = prevIdx[b * strideLen + cur]
            if cur < 0 { return nil }
        }

        var mapped: [Int: Int64] = [:]
        mapped.reserveCapacity(blockCount)
        for b in 0..<blockCount {
            guard let paraIdx = blocks[b].paraIndex else { continue }
            mapped[paraIdx] = candidates[boundary[b]].ms
        }
        guard mapped.count >= 2 else { return nil }
        return AlignmentResult(paraStartMs: mapped, cost: finalCost)
    }

    // MARK: - Character & Number Weighting Helpers

    private static func spokenNumberWeight(_ token: String) -> Double {
        if let dotIdx = token.firstIndex(of: ".") {
            let intPart = String(token[..<dotIdx])
            let fracPart = String(token[token.index(after: dotIdx)...])
            return spokenIntegerWeight(intPart) + 1.0 + Double(fracPart.count)
        }
        return spokenIntegerWeight(token)
    }

    private static func spokenIntegerWeight(_ digits: String) -> Double {
        let len = digits.count
        guard len > 0 else { return 0 }
        if len == 1 { return 1.0 }
        if len == 2, let n = Int(digits) {
            if n == 10 { return 1.0 }
            if n < 20 || n % 10 == 0 { return 2.0 }
            return 2.8
        }
        if len == 3, let n = Int(digits) {
            if n % 100 == 0 { return 2.0 }
            if n % 10 == 0 { return 3.2 }
            return 4.0
        }
        // 4+ digit numbers (years like 2078, IDs, large numbers) average ~1 syllable per digit.
        return Double(len)
    }

    private static func isSpokenScalar(_ sc: UnicodeScalar) -> Bool {
        let v = sc.value
        if isCJKScalar(v) || isASCIIDigit(sc) || isASCIILetter(sc) { return true }
        return CharacterSet.letters.contains(sc) || CharacterSet.decimalDigits.contains(sc)
    }

    private static func isCJKScalar(_ v: UInt32) -> Bool {
        (0x4E00...0x9FFF).contains(v)
            || (0x3400...0x4DBF).contains(v)
            || (0xF900...0xFAFF).contains(v)
            || (0x3040...0x30FF).contains(v)
            || (0xAC00...0xD7AF).contains(v)
    }

    private static func isASCIIDigit(_ sc: UnicodeScalar) -> Bool {
        (0x30...0x39).contains(sc.value)
    }

    private static func isASCIIUpper(_ sc: UnicodeScalar) -> Bool {
        (0x41...0x5A).contains(sc.value)
    }

    private static func isASCIILetter(_ sc: UnicodeScalar) -> Bool {
        (0x41...0x5A).contains(sc.value) || (0x61...0x7A).contains(sc.value)
    }

    private static let silentPunctuation = CharacterSet(charactersIn: "“”‘’「」『』《》〈〉（）()[]【】\"'")
    private static let strongPausePunctuation = CharacterSet(charactersIn: "。！？!?.…—")
    private static let softPausePunctuation = CharacterSet(charactersIn: "，,、；;：:")

    private static func normalizedComparisonKey(_ raw: String) -> String {
        let stripped = raw.unicodeScalars.filter {
            !CharacterSet.whitespacesAndNewlines.contains($0) && !CharacterSet.punctuationCharacters.contains($0)
        }
        return String(String.UnicodeScalarView(stripped)).lowercased()
    }
}

/// Bounded in-memory + disk-persisted cache of aligned paragraph start timestamps
/// keyed by `(bookId, itemId, toneId)` so relaunches skip re-downloading and re-decoding audio.
public actor FanqieAlignmentCache {
    public static let shared = FanqieAlignmentCache()

    private let maxEntries = 32
    private let maxDiskFiles = 200
    private let maxDiskBytes: Int64 = 4 * 1024 * 1024
    private var storage: [String: [Int: Int64]] = [:]
    private var order: [String] = []
    private let diskDir: URL?
    private var diskWritesSincePrune = 0

    public init(directory: URL? = nil) {
        if let directory {
            self.diskDir = directory
        } else {
            let caches = try? FileManager.default.url(
                for: .cachesDirectory,
                in: .userDomainMask,
                appropriateFor: nil,
                create: true
            )
            self.diskDir = caches?.appending(path: "FanqieAlignments", directoryHint: .isDirectory)
        }
        if let diskDir {
            try? FileManager.default.createDirectory(at: diskDir, withIntermediateDirectories: true)
        }
    }

    private func fileURL(for key: String) -> URL? {
        guard let diskDir else { return nil }
        let safe = key.replacingOccurrences(of: "|", with: "_")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "..", with: "_")
        return diskDir.appending(path: "\(safe).json")
    }

    public func get(bookId: String, itemId: String, toneId: Int64) -> [Int: Int64]? {
        let key = "\(bookId)|\(itemId)|\(toneId)"
        if let value = storage[key] {
            if let idx = order.firstIndex(of: key) {
                order.remove(at: idx)
                order.append(key)
            }
            return value
        }
        if let url = fileURL(for: key),
           let data = try? Data(contentsOf: url),
           let decoded = try? JSONDecoder().decode([String: Int64].self, from: data) {
            var map: [Int: Int64] = [:]
            for (k, v) in decoded {
                if let idx = Int(k) { map[idx] = v }
            }
            if !map.isEmpty {
                storeInMemory(map, key: key)
                return map
            }
        }
        return nil
    }

    public func set(_ value: [Int: Int64], bookId: String, itemId: String, toneId: Int64) {
        guard !value.isEmpty else { return }
        let key = "\(bookId)|\(itemId)|\(toneId)"
        storeInMemory(value, key: key)
        if let url = fileURL(for: key) {
            let stringKeyed = Dictionary(uniqueKeysWithValues: value.map { (String($0.key), $0.value) })
            if let data = try? JSONEncoder().encode(stringKeyed) {
                try? data.write(to: url, options: .atomic)
                diskWritesSincePrune += 1
                if diskWritesSincePrune >= 8 {
                    diskWritesSincePrune = 0
                    pruneDiskIfNeeded()
                }
            }
        }
    }

    public var diskUsageBytes: Int64 {
        guard let diskDir,
              let urls = try? FileManager.default.contentsOfDirectory(
                  at: diskDir,
                  includingPropertiesForKeys: [.fileSizeKey]
              ) else { return 0 }
        return urls.reduce(0) { acc, url in
            acc + Int64((try? url.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
        }
    }

    private func pruneDiskIfNeeded() {
        guard let diskDir,
              let urls = try? FileManager.default.contentsOfDirectory(
                  at: diskDir,
                  includingPropertiesForKeys: [.contentModificationDateKey, .fileSizeKey]
              ) else { return }
        var entries: [(url: URL, mtime: Date, size: Int64)] = []
        var totalBytes: Int64 = 0
        for url in urls where url.pathExtension == "json" {
            let values = try? url.resourceValues(forKeys: [.contentModificationDateKey, .fileSizeKey])
            let size = Int64(values?.fileSize ?? 0)
            totalBytes += size
            entries.append((url, values?.contentModificationDate ?? .distantPast, size))
        }
        guard entries.count > maxDiskFiles || totalBytes > maxDiskBytes else { return }
        entries.sort { $0.mtime < $1.mtime }
        var remainingCount = entries.count
        for entry in entries {
            guard remainingCount > maxDiskFiles || totalBytes > maxDiskBytes else { break }
            try? FileManager.default.removeItem(at: entry.url)
            remainingCount -= 1
            totalBytes -= entry.size
        }
    }

    public func clearMemory() {
        storage.removeAll()
        order.removeAll()
    }

    public func clearAll() {
        clearMemory()
        if let diskDir {
            try? FileManager.default.removeItem(at: diskDir)
            try? FileManager.default.createDirectory(at: diskDir, withIntermediateDirectories: true)
        }
    }

    private func storeInMemory(_ value: [Int: Int64], key: String) {
        storage[key] = value
        if let idx = order.firstIndex(of: key) {
            order.remove(at: idx)
        }
        order.append(key)
        while order.count > maxEntries {
            let evicted = order.removeFirst()
            storage.removeValue(forKey: evicted)
        }
    }
}
