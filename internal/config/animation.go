package config

const MaxAnimationMillis = 1<<31 - 1

// AnimationSettings controls the timing of scrolling text, in milliseconds.
type AnimationSettings struct {
	StartDelayMS  int `json:"start_delay_ms"`
	StepMS        int `json:"step_ms"`
	IPhoneStepMS  int `json:"iphone_step_ms"`
	RepeatDelayMS int `json:"repeat_delay_ms"`
}

func defaultAnimationSettings() AnimationSettings {
	return AnimationSettings{StartDelayMS: 1000, StepMS: 300, IPhoneStepMS: 450, RepeatDelayMS: 5000}
}

func (a *AnimationSettings) normalize() {
	defaults := defaultAnimationSettings()
	a.StartDelayMS = min(max(a.StartDelayMS, 0), MaxAnimationMillis)
	a.RepeatDelayMS = min(max(a.RepeatDelayMS, 0), MaxAnimationMillis)
	if a.StepMS < 1 || a.StepMS > MaxAnimationMillis {
		a.StepMS = defaults.StepMS
	}
	if a.IPhoneStepMS < 1 || a.IPhoneStepMS > MaxAnimationMillis {
		a.IPhoneStepMS = defaults.IPhoneStepMS
	}
}
