// SPDX-License-Identifier: Unlicense OR MIT

package komarugram.phone;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Person;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.drawable.Icon;
import android.media.AudioAttributes;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.media.Ringtone;
import android.media.RingtoneManager;
import android.os.Build;
import android.os.PowerManager;
import android.os.VibrationEffect;
import android.os.Vibrator;

/**
 * Phone is what Go calls of a call (phone_android.go): its notification, its
 * ring, and where its sound goes. The methods are as intent.Call wants them.
 */
final class Phone {
	static final int ID = 3;
	static final String ANSWER = "answer", HANG_UP = "hangup";
	private static final String INCOMING = "calls", ONGOING = "call";

	/** Texts are a call, as Go tells of it. */
	static final class Texts {
		String name, status, answer, decline, end, channel;
		boolean incoming, active;
	}

	private static Texts texts;
	private static Ringtone ringtone;
	private static Vibrator vibrator;
	private static AudioFocusRequest focus;
	private static PowerManager.WakeLock near, bright;
	private static boolean talking, speaker, seen;

	private Phone() {}

	private static native void acted(String action);

	static void act(String action) {
		try {
			acted(action);
		} catch (UnsatisfiedLinkError e) {
			// The process of the call is gone, and the call with it.
		}
	}

	static synchronized Texts texts() {
		return texts;
	}


	/**
	 * show tells of the call. fields are its texts, with zeros between them;
	 * state is 1 for one that comes in, 2 for one on its way, 3 for one both
	 * sides talk in.
	 */
	static synchronized String show(Context ctx, String fields, String unused, long state) {
		try {
			String[] f = fields.split("\0", 6);
			Texts t = new Texts();
			t.name = f[0];
			t.status = f[1];
			t.answer = f[2];
			t.decline = f[3];
			t.end = f[4];
			t.channel = f[5];
			t.incoming = state == 1;
			t.active = state == 3;
			boolean rang = texts != null && texts.incoming;
			texts = t;
			if (t.incoming) {
				if (!rang) {
					manager(ctx).notify(ID, notification(ctx));
					ring(ctx);
				}
				return "";
			}
			quiet();
			CallActivity.over();
			talk(ctx);
			if (ctx.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
				CallService.keep(ctx);
			} else {
				manager(ctx).notify(ID, notification(ctx));
			}
			return "";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	static synchronized String hide(Context ctx, String unused, String unused2, long id) {
		texts = null;
		try {
			quiet();
			CallActivity.over();
			CallService.drop();
			manager(ctx).cancel(ID);
			hush(ctx);
			return "";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	private static NotificationManager manager(Context ctx) {
		return (NotificationManager)ctx.getSystemService(Context.NOTIFICATION_SERVICE);
	}

	static synchronized Notification notification(Context ctx) {
		Texts t = texts;
		if (t == null) {
			t = new Texts();
			t.name = t.status = t.end = t.channel = "";
		}
		Notification.Builder b;
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			String id = t.incoming ? INCOMING : ONGOING;
			NotificationChannel c = new NotificationChannel(id, t.channel, t.incoming ? NotificationManager.IMPORTANCE_HIGH : NotificationManager.IMPORTANCE_LOW);
			c.setSound(null, null); // ring sees to it
			c.setLockscreenVisibility(Notification.VISIBILITY_PUBLIC);
			manager(ctx).createNotificationChannel(c);
			b = new Notification.Builder(ctx, id);
		} else {
			b = new Notification.Builder(ctx);
			b.setPriority(t.incoming ? Notification.PRIORITY_MAX : Notification.PRIORITY_LOW);
		}
		b.setSmallIcon(Icon.createWithResource(ctx, android.R.drawable.sym_action_call))
			.setContentTitle(t.name)
			.setContentText(t.status)
			.setCategory(Notification.CATEGORY_CALL)
			.setVisibility(Notification.VISIBILITY_PUBLIC)
			.setShowWhen(false)
			.setOngoing(true);
		PendingIntent end = PendingIntent.getBroadcast(ctx, 1, new Intent(ctx, CallReceiver.class), PendingIntent.FLAG_IMMUTABLE);
		if (t.incoming) {
			PendingIntent whole = PendingIntent.getActivity(ctx, 2, new Intent(ctx, CallActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK), PendingIntent.FLAG_IMMUTABLE);
			PendingIntent answer = PendingIntent.getActivity(ctx, 3,
				new Intent(ctx, CallActivity.class).setAction(ANSWER).putExtra(CallActivity.ANSWER, true).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
				PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
			b.setContentIntent(whole).setFullScreenIntent(whole, true);
			if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
				b.setStyle(Notification.CallStyle.forIncomingCall(person(t), end, answer));
			} else {
				b.addAction(new Notification.Action.Builder(null, t.decline, end).build());
				b.addAction(new Notification.Action.Builder(null, t.answer, answer).build());
			}
			return b.build();
		}
		Intent client = ctx.getPackageManager().getLaunchIntentForPackage(ctx.getPackageName());
		if (client != null) {
			b.setContentIntent(PendingIntent.getActivity(ctx, 4, client, PendingIntent.FLAG_IMMUTABLE));
		}
		// The style of a call is only for a service's notification, or one
		// that takes the whole screen.
		return b.addAction(new Notification.Action.Builder(null, t.end, end).build()).build();
	}

	private static Person person(Texts t) {
		return new Person.Builder().setName(t.name.isEmpty() ? " " : t.name).setImportant(true).build();
	}

	/** ring rings and vibrates as the user set the phone to for calls. */
	private static void ring(Context ctx) {
		int mode = ((AudioManager)ctx.getSystemService(Context.AUDIO_SERVICE)).getRingerMode();
		if (mode == AudioManager.RINGER_MODE_NORMAL) {
			ringtone = RingtoneManager.getRingtone(ctx, RingtoneManager.getDefaultUri(RingtoneManager.TYPE_RINGTONE));
			if (ringtone != null) {
				ringtone.setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE).build());
				if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
					ringtone.setLooping(true);
				}
				ringtone.play();
			}
		}
		if (mode != AudioManager.RINGER_MODE_SILENT) {
			vibrator = (Vibrator)ctx.getSystemService(Context.VIBRATOR_SERVICE);
			long[] beat = {0, 1000, 1000};
			if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
				vibrator.vibrate(VibrationEffect.createWaveform(beat, 0),
					new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE).build());
			} else {
				vibrator.vibrate(beat, 0);
			}
		}
	}

	private static void quiet() {
		if (ringtone != null) {
			ringtone.stop();
			ringtone = null;
		}
		if (vibrator != null) {
			vibrator.cancel();
			vibrator = null;
		}
	}

	private static AudioManager audio(Context ctx) {
		return (AudioManager)ctx.getSystemService(Context.AUDIO_SERVICE);
	}

	/** talk has the phone sound as in a call, until hush. */
	private static void talk(Context ctx) {
		if (talking) {
			watch(ctx);
			return;
		}
		talking = true;
		AudioManager a = audio(ctx);
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			focus = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
				.setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
					.setContentType(AudioAttributes.CONTENT_TYPE_SPEECH).build())
				.build();
			a.requestAudioFocus(focus);
		} else {
			a.requestAudioFocus(null, AudioManager.STREAM_VOICE_CALL, AudioManager.AUDIOFOCUS_GAIN_TRANSIENT);
		}
		a.setMode(AudioManager.MODE_IN_COMMUNICATION);
		route(ctx);
		watch(ctx);
	}

	private static void hush(Context ctx) {
		if (!talking) {
			return;
		}
		talking = speaker = seen = false;
		watch(ctx);
		light(ctx, false);
		AudioManager a = audio(ctx);
		if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
			a.clearCommunicationDevice();
		} else {
			a.setSpeakerphoneOn(false);
		}
		a.setMode(AudioManager.MODE_NORMAL);
		if (focus != null && Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
			a.abandonAudioFocusRequest(focus);
			focus = null;
		} else {
			a.abandonAudioFocus(null);
		}
	}

	/** speaker turns the loudspeaker on for 1. */
	static synchronized String speaker(Context ctx, String unused, String unused2, long on) {
		speaker = on == 1;
		try {
			if (talking) {
				route(ctx);
				watch(ctx);
			}
			return "";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	/**
	 * pictures tells with 1 that the user watches the call. The screen stays
	 * on meanwhile, and the first time the sound becomes loud, but with a
	 * headset; the answer is then "loud".
	 */
	static synchronized String pictures(Context ctx, String unused, String unused2, long on) {
		try {
			light(ctx, on == 1 && talking);
			if (on != 1 || !talking || seen) {
				return "";
			}
			seen = true;
			if (speaker || headset(ctx)) {
				return "";
			}
			speaker = true;
			route(ctx);
			watch(ctx);
			return "loud";
		} catch (RuntimeException e) {
			return "!" + e;
		}
	}

	private static boolean headset(Context ctx) {
		for (AudioDeviceInfo d : audio(ctx).getDevices(AudioManager.GET_DEVICES_OUTPUTS)) {
			switch (d.getType()) {
			case AudioDeviceInfo.TYPE_BUILTIN_EARPIECE:
			case AudioDeviceInfo.TYPE_BUILTIN_SPEAKER:
			case AudioDeviceInfo.TYPE_TELEPHONY:
			case 24: // TYPE_BUILTIN_SPEAKER_SAFE, of Android 11
			case 25: // TYPE_REMOTE_SUBMIX
				continue;
			}
			return true;
		}
		return false;
	}

	/** light keeps the screen on, until told not to. */
	@SuppressWarnings("deprecation")
	private static void light(Context ctx, boolean on) {
		if (bright == null) {
			if (!on) {
				return;
			}
			PowerManager p = (PowerManager)ctx.getSystemService(Context.POWER_SERVICE);
			bright = p.newWakeLock(PowerManager.SCREEN_BRIGHT_WAKE_LOCK, "komarugram:pictures");
			bright.setReferenceCounted(false);
		}
		if (on) {
			bright.acquire(4 * 60 * 60 * 1000L);
		} else {
			bright.release();
		}
	}

	/**
	 * route sends the sound to the loudspeaker if asked, else to a headset, or
	 * to the earpiece.
	 */
	private static void route(Context ctx) {
		AudioManager a = audio(ctx);
		if (Build.VERSION.SDK_INT < Build.VERSION_CODES.S) {
			a.setSpeakerphoneOn(speaker);
			return;
		}
		int[] order = speaker ? new int[] {AudioDeviceInfo.TYPE_BUILTIN_SPEAKER} : new int[] {
			AudioDeviceInfo.TYPE_BLE_HEADSET, AudioDeviceInfo.TYPE_BLUETOOTH_SCO, AudioDeviceInfo.TYPE_HEARING_AID,
			AudioDeviceInfo.TYPE_WIRED_HEADSET, AudioDeviceInfo.TYPE_WIRED_HEADPHONES, AudioDeviceInfo.TYPE_USB_HEADSET,
			AudioDeviceInfo.TYPE_BUILTIN_EARPIECE,
		};
		for (int type : order) {
			for (AudioDeviceInfo d : a.getAvailableCommunicationDevices()) {
				if (d.getType() == type && a.setCommunicationDevice(d)) {
					return;
				}
			}
		}
	}

	/** watch turns the screen off by the ear, but for the loudspeaker. */
	private static void watch(Context ctx) {
		boolean on = talking && !speaker;
		if (near == null) {
			PowerManager p = (PowerManager)ctx.getSystemService(Context.POWER_SERVICE);
			if (!on || !p.isWakeLockLevelSupported(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK)) {
				return;
			}
			near = p.newWakeLock(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK, "komarugram:call");
			near.setReferenceCounted(false);
		}
		if (on) {
			near.acquire(4 * 60 * 60 * 1000L);
		} else {
			near.release();
		}
	}
}
