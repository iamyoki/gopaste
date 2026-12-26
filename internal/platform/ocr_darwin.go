//go:build darwin

package platform

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"

	"gopaste/internal/domain/clip"
)

const (
	visionFrameworkPath     = "/System/Library/Frameworks/Vision.framework/Vision"
	foundationFrameworkPath = "/System/Library/Frameworks/Foundation.framework/Foundation"

	vnRequestTextRecognitionLevelAccurate uintptr = 0
)

var (
	darwinOCROnce sync.Once
	darwinOCRErr  error
)

func loadDarwinVision() error {
	darwinOCROnce.Do(func() {
		if _, err := purego.Dlopen(foundationFrameworkPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			darwinOCRErr = fmt.Errorf("platform: load Foundation: %w", err)
			return
		}
		if _, err := purego.Dlopen(visionFrameworkPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			darwinOCRErr = fmt.Errorf("platform: load Vision: %w", err)
			return
		}
	})
	return darwinOCRErr
}

func cStringToGo(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	if n == 0 {
		return ""
	}
	return string(unsafe.Slice(p, n))
}

func nsErrorMessage(nsErr objc.ID) string {
	if nsErr == 0 {
		return "unknown error"
	}
	selDesc := objc.RegisterName("localizedDescription")
	selUTF8 := objc.RegisterName("UTF8String")
	if selDesc == 0 || selUTF8 == 0 {
		return "unknown error"
	}
	desc := nsErr.Send(selDesc)
	if desc == 0 {
		return "unknown error"
	}
	if msg := cStringToGo(objc.Send[*byte](desc, selUTF8)); msg != "" {
		return msg
	}
	return "unknown error"
}

type nsRange struct {
	_        structs.HostLayout
	Location uintptr
	Length   uintptr
}

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type cgSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type cgRect struct {
	_      structs.HostLayout
	Origin cgPoint
	Size   cgSize
}

func visionRectToOCRBlock(text string, x, y, w, h float64) clip.OCRBlock {
	return clip.OCRBlock{
		Text:   text,
		X:      x,
		Y:      1.0 - (y + h),
		Width:  w,
		Height: h,
	}
}

type darwinOCR struct{}

var (
	_ clip.OCR           = darwinOCR{}
	_ clip.StructuredOCR = darwinOCR{}
)

// NewOCR returns the macOS offline OCR adapter backed by Apple Vision via purego.
func NewOCR() clip.OCR { return darwinOCR{} }

func (d darwinOCR) Recognize(ctx context.Context, imageData []byte) (string, error) {
	res, err := d.RecognizeStructured(ctx, imageData)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

func (darwinOCR) RecognizeStructured(ctx context.Context, imageData []byte) (clip.OCRResult, error) {
	if err := ctx.Err(); err != nil {
		return clip.OCRResult{}, err
	}
	if len(imageData) == 0 {
		return clip.OCRResult{}, errors.New("platform: empty image data")
	}
	if err := loadDarwinVision(); err != nil {
		return clip.OCRResult{}, err
	}

	var (
		result clip.OCRResult
		recErr error
	)
	apple.WithAutoreleasePool(func() {
		nsDataClass := objc.GetClass("NSData")
		nsDictClass := objc.GetClass("NSDictionary")
		nsArrayClass := objc.GetClass("NSArray")
		nsMutableArrayClass := objc.GetClass("NSMutableArray")
		nsStringClass := objc.GetClass("NSString")
		handlerClass := objc.GetClass("VNImageRequestHandler")
		reqClass := objc.GetClass("VNRecognizeTextRequest")
		if nsDataClass == 0 || nsDictClass == 0 || nsArrayClass == 0 || handlerClass == 0 || reqClass == 0 {
			recErr = errors.New("platform: Apple Vision Objective-C classes unavailable")
			return
		}

		selAlloc := objc.RegisterName("alloc")
		selInit := objc.RegisterName("init")
		selRelease := objc.RegisterName("release")
		selDataWithBytesLen := objc.RegisterName("dataWithBytes:length:")
		selDictionary := objc.RegisterName("dictionary")
		selArray := objc.RegisterName("array")
		selAddObject := objc.RegisterName("addObject:")
		selArrayWithObject := objc.RegisterName("arrayWithObject:")
		selStringWithUTF8 := objc.RegisterName("stringWithUTF8String:")
		selInitWithDataOpts := objc.RegisterName("initWithData:options:")
		selRespondsToSel := objc.RegisterName("respondsToSelector:")
		selSetRecLevel := objc.RegisterName("setRecognitionLevel:")
		selSetLangCorr := objc.RegisterName("setUsesLanguageCorrection:")
		selSetAutoDetectLang := objc.RegisterName("setAutomaticallyDetectsLanguage:")
		selSetRecLangs := objc.RegisterName("setRecognitionLanguages:")
		selPerformReqsErr := objc.RegisterName("performRequests:error:")
		selResults := objc.RegisterName("results")
		selCount := objc.RegisterName("count")
		selObjectAtIndex := objc.RegisterName("objectAtIndex:")
		selTopCandidates := objc.RegisterName("topCandidates:")
		selFirstObject := objc.RegisterName("firstObject")
		selString := objc.RegisterName("string")
		selLength := objc.RegisterName("length")
		selBoundingBoxForRangeErr := objc.RegisterName("boundingBoxForRange:error:")
		selBoundingBox := objc.RegisterName("boundingBox")
		selUTF8String := objc.RegisterName("UTF8String")

		if selAlloc == 0 || selInit == 0 || selRelease == 0 ||
			selDataWithBytesLen == 0 || selDictionary == 0 || selArrayWithObject == 0 ||
			selInitWithDataOpts == 0 || selSetRecLevel == 0 || selSetLangCorr == 0 ||
			selPerformReqsErr == 0 || selResults == 0 || selCount == 0 ||
			selObjectAtIndex == 0 || selTopCandidates == 0 || selFirstObject == 0 ||
			selString == 0 || selUTF8String == 0 {
			recErr = errors.New("platform: Apple Vision selectors unavailable")
			return
		}

		data := objc.ID(nsDataClass).Send(selDataWithBytesLen, unsafe.Pointer(&imageData[0]), uintptr(len(imageData)))
		runtime.KeepAlive(imageData)
		if data == 0 {
			recErr = errors.New("platform: NSData creation failed")
			return
		}

		emptyOpts := objc.ID(nsDictClass).Send(selDictionary)
		if emptyOpts == 0 {
			recErr = errors.New("platform: NSDictionary creation failed")
			return
		}

		handler := objc.ID(handlerClass).Send(selAlloc).Send(selInitWithDataOpts, data, emptyOpts)
		if handler == 0 {
			recErr = errors.New("platform: VNImageRequestHandler creation failed")
			return
		}
		defer handler.Send(selRelease)

		req := objc.ID(reqClass).Send(selAlloc).Send(selInit)
		if req == 0 {
			recErr = errors.New("platform: VNRecognizeTextRequest creation failed")
			return
		}
		defer req.Send(selRelease)

		req.Send(selSetRecLevel, vnRequestTextRecognitionLevelAccurate)
		req.Send(selSetLangCorr, true)
		// Enable automatic language detection on macOS 13+ and configure
		// zh-Hans + en-US as explicit recognition languages for offline CJK/Latin OCR.
		if selRespondsToSel != 0 {
			if selSetRecLangs != 0 && nsMutableArrayClass != 0 && nsStringClass != 0 &&
				selArray != 0 && selAddObject != 0 && selStringWithUTF8 != 0 &&
				objc.Send[bool](req, selRespondsToSel, selSetRecLangs) {
				langs := objc.ID(nsMutableArrayClass).Send(selArray)
				if langs != 0 {
					for _, raw := range [][]byte{[]byte("zh-Hans\x00"), []byte("en-US\x00")} {
						nsLang := objc.ID(nsStringClass).Send(selStringWithUTF8, unsafe.Pointer(&raw[0]))
						runtime.KeepAlive(raw)
						if nsLang != 0 {
							langs.Send(selAddObject, nsLang)
						}
					}
					req.Send(selSetRecLangs, langs)
				}
			}
			if selSetAutoDetectLang != 0 && objc.Send[bool](req, selRespondsToSel, selSetAutoDetectLang) {
				req.Send(selSetAutoDetectLang, true)
			}
		}

		requests := objc.ID(nsArrayClass).Send(selArrayWithObject, req)
		if requests == 0 {
			recErr = errors.New("platform: NSArray creation failed")
			return
		}

		if err := ctx.Err(); err != nil {
			recErr = err
			return
		}

		var nsErr objc.ID
		ok := objc.Send[bool](handler, selPerformReqsErr, requests, &nsErr)
		if !ok {
			recErr = fmt.Errorf("platform: Vision performRequests failed: %s", nsErrorMessage(nsErr))
			return
		}

		results := req.Send(selResults)
		if results == 0 {
			return
		}
		count := objc.Send[uintptr](results, selCount)
		lines := make([]string, 0, count)
		blocks := make([]clip.OCRBlock, 0, count)
		for i := uintptr(0); i < count; i++ {
			obs := results.Send(selObjectAtIndex, i)
			if obs == 0 {
				continue
			}
			candidates := obs.Send(selTopCandidates, uintptr(1))
			if candidates == 0 {
				continue
			}
			top := candidates.Send(selFirstObject)
			if top == 0 {
				continue
			}
			nsStr := top.Send(selString)
			if nsStr == 0 {
				continue
			}
			line := cStringToGo(objc.Send[*byte](nsStr, selUTF8String))
			if line == "" {
				continue
			}
			lines = append(lines, line)

			if selBoundingBox != 0 {
				boxObs := objc.ID(0)
				if selLength != 0 && selBoundingBoxForRangeErr != 0 {
					nsLen := objc.Send[uintptr](nsStr, selLength)
					var boxErr objc.ID
					boxObs = objc.Send[objc.ID](top, selBoundingBoxForRangeErr, nsRange{Location: 0, Length: nsLen}, &boxErr)
				}
				if boxObs == 0 {
					boxObs = obs
				}
				rect := objc.Send[cgRect](boxObs, selBoundingBox)
				blocks = append(blocks, visionRectToOCRBlock(line, rect.Origin.X, rect.Origin.Y, rect.Size.Width, rect.Size.Height))
			}
		}
		result = clip.OCRResult{
			Text:   strings.Join(lines, "\n"),
			Blocks: clip.NormalizeOCRBlocks(blocks),
		}
	})
	return result, recErr
}
