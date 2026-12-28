// Command http-json is a plugin of The Ark that reads values out of the JSON that an HTTP address answers
// with. It is also an example of how to write one: see README.md.
package main

import "github.com/lein3000zzz/the-ark/pkg/pluginsdk"

func main() { pluginsdk.Serve(newPlugin()) }
