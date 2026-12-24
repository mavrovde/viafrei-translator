# Recorded answers

`answers.json` holds what viafrei-api answered before its translation code moved here (its commit is in `source`): 104 texts of
every kind, in all 21 languages, with an empty store, with half of the sentences stored and with all of them, and the sentences
each answer handed to the fill. `internal/app/answer/recorded_test.go` holds this service to it.

The texts are made up in the form of traffic messages; they name no private person. A stored sentence is its masked German
between two `~`, so no model is needed.

It was recorded with `record_test.go.txt`, a test that runs inside viafrei-api at that commit; its first lines say how. A
wanted change of an answer changes this file in the same commit, and the reviewer sees which answers change.
