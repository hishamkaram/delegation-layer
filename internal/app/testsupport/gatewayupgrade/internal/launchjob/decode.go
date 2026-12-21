package launchjob

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
)

type Job struct {
	Label     string
	Arguments []string
	Path      string
}

func Decode(data []byte) (Job, error) {
	var job Job
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return job, err
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if err = decoder.DecodeElement(&key, &start); err != nil {
			return job, err
		}
		if err = decodeValue(decoder, &job, key); err != nil {
			return job, err
		}
	}
	if job.Label == "" || len(job.Arguments) < 2 || job.Path == "" {
		return job, errors.New("incomplete GUI job plist")
	}
	return job, nil
}

func decodeValue(decoder *xml.Decoder, job *Job, key string) error {
	switch key {
	case "Label":
		return decoder.Decode(&job.Label)
	case "ProgramArguments":
		var array struct {
			Strings []string `xml:"string"`
		}
		if err := decoder.Decode(&array); err != nil {
			return err
		}
		job.Arguments = array.Strings
	case "EnvironmentVariables":
		var environment struct {
			Keys   []string `xml:"key"`
			Values []string `xml:"string"`
		}
		if err := decoder.Decode(&environment); err != nil {
			return err
		}
		if len(environment.Keys) != 1 || environment.Keys[0] != "PATH" || len(environment.Values) != 1 {
			return errors.New("GUI fixture received environment other than PATH")
		}
		job.Path = environment.Values[0]
	default:
		var ignored struct {
			Value string `xml:",innerxml"`
		}
		return decoder.Decode(&ignored)
	}
	return nil
}
