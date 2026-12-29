// networkform.go reads the part of the finished list that is about the network, which has a form of its own.

package place

import (
	"encoding/json"
	"fmt"

	"github.com/Knatte18/tenter/internal/form"
)

// networkForm is what a List says about the network, as it is written.
type networkForm struct {
	StartFolder   form.Bytes    `json:"start_folder"`
	ProjectFolder form.Bytes    `json:"project_folder"`
	Network       []addressForm `json:"network"`
	EveryAddress  bool          `json:"every_address"`
	Entries       []entryForm   `json:"entries"`
	FalseKey      *form.Bytes   `json:"false_key"`
}

// formOfNetwork returns what a list says about the network as it is written.
// The variables that a login is renewed with are left out of the entries.
func formOfNetwork(list List) networkForm {
	return networkForm{
		StartFolder:   form.Bytes(list.StartFolder),
		ProjectFolder: form.Bytes(list.ProjectFolder),
		Network:       form.Each(list.Network, formOfAddress),
		EveryAddress:  list.EveryAddress,
		Entries: form.Each(list.Entries, func(one Entry) entryForm {
			written := formOfEntry(one)
			if written.Login != nil {
				written.Login.RenewEnvironment = []variableForm{}
			}
			return written
		}),
		FalseKey: form.OrNull(form.Bytes(list.FalseKey)),
	}
}

// DecodeNetwork returns a list that holds only what content says about the network, in the form for that part:
// the addresses, the entries, the false key, and the folders of the project and the start.
func DecodeNetwork(content []byte) (List, error) {
	var written networkForm
	err := json.Unmarshal(content, &written)
	list := List{
		StartFolder:   string(written.StartFolder),
		ProjectFolder: string(written.ProjectFolder),
		Network:       eachRead(written.Network, addressForm.address),
		EveryAddress:  written.EveryAddress,
		Entries:       eachRead(written.Entries, entryForm.entry),
		FalseKey:      string(form.OrZero(written.FalseKey)),
	}
	if err == nil {
		err = form.CheckFields(content, formOfNetwork(list))
	}
	if err != nil {
		return List{}, fmt.Errorf("what the finished list says about the network cannot be read: %w", err)
	}
	return list, nil
}
