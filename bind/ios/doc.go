// Package earshot is the gomobile binding for iOS. gomobile bind turns it
// into Earshot.xcframework; the Swift bridge is its only caller.
//
// The package wraps adapter/host one-to-one and adds iOS names for audio
// session interruptions. It exports only types gomobile can bind; the
// archtest boundary test checks the surface against a golden file.
package earshot
