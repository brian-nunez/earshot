// Package earshot is the gomobile binding for Android. gomobile bind turns
// it into earshot.aar; the Kotlin bridge is its only caller.
//
// The package wraps adapter/host one-to-one and adds Android names for
// audio focus changes. It exports only types gomobile can bind; the
// archtest boundary test checks the surface against a golden file.
package earshot
