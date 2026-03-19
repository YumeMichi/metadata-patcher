package config

import (
	"encoding/json"
	"fmt"
	"metadata-patcher/utils"
	"os"
	"strconv"
	"time"
)

var (
	confFile = "./config.json"
	Conf     = &Configs{}
)

type Configs struct {
	Verbose bool      `json:"verbose"`
	Patcher []Patcher `json:"patcher"`
}

type Patcher struct {
	Target      string `json:"target"`
	Replacement string `json:"replacement"`
}

func defaultConfigs() *Configs {
	return &Configs{
		Verbose: true,
		Patcher: []Patcher{
			{
				Target:      "https://api.garupa.jp/api/",
				Replacement: "https://garupa.killkiss.me/",
			},
			{
				Target:      "apis.game.starlight-stage.jp/",
				Replacement: "starlight-stages.killkiss.me/",
			},
			{
				Target:      "v1api.nogifes.jp",
				Replacement: "nogizaka-fes.killkiss.me",
			},
			{
				Target:      "v2api.nogifes.jp",
				Replacement: "nogizaka-fes.killkiss.me",
			},
		},
	}
}

func loadConf() *Configs {
	if !utils.PathExists(confFile) {
		_ = defaultConfigs().Save()
		fmt.Println("Configuration file has been generated. Please modify and re-run the program.")
		os.Exit(0)
	}
	c := Configs{}
	err := json.Unmarshal(utils.ReadAllText(confFile), &c)
	if err != nil {
		_ = os.Rename(confFile, confFile+".backup"+strconv.FormatInt(time.Now().Unix(), 10))
		_ = defaultConfigs().Save()
		fmt.Println("Configuration file has been generated. Please modify and re-run the program.")
		os.Exit(0)
	}
	c = Configs{}
	_ = json.Unmarshal(utils.ReadAllText(confFile), &c)
	return &c
}

func SaveConf(c *Configs) {
	c.Save()
}

func (c *Configs) Save() error {
	data, err := json.MarshalIndent(c, "", "    ")
	if err != nil {
		return err
	}
	utils.WriteAllText(confFile, data)
	return nil
}

func Init() {
	Conf = loadConf()
}
