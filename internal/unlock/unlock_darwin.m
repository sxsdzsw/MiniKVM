#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ApplicationServices/ApplicationServices.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#include <string.h>
#include <unistd.h>

static NSString * const kMiniKVMKeychainService = @"com.minikvm.autounlock";

static NSMutableDictionary *mk_keychain_base_query(void) {
    NSString *account = NSUserName() ?: @"default";
    return [@{
        (__bridge id)kSecClass: (__bridge id)kSecClassGenericPassword,
        (__bridge id)kSecAttrService: kMiniKVMKeychainService,
        (__bridge id)kSecAttrAccount: account,
    } mutableCopy];
}

int mk_unlock_save_password(const char *pwd) {
    if (pwd == NULL || pwd[0] == '\0') {
        return -1;
    }
    @autoreleasepool {
        NSMutableDictionary *delQuery = mk_keychain_base_query();
        SecItemDelete((__bridge CFDictionaryRef)delQuery);

        NSData *data = [NSData dataWithBytes:pwd length:strlen(pwd)];
        NSMutableDictionary *addQuery = mk_keychain_base_query();
        addQuery[(__bridge id)kSecValueData] = data;
        addQuery[(__bridge id)kSecAttrLabel] = @"MiniKVM Auto Unlock";
        addQuery[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleAfterFirstUnlock;
        OSStatus st = SecItemAdd((__bridge CFDictionaryRef)addQuery, NULL);
        return (int)st;
    }
}

int mk_unlock_has_password(void) {
    @autoreleasepool {
        NSMutableDictionary *q = mk_keychain_base_query();
        q[(__bridge id)kSecReturnAttributes] = @YES;
        q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef out = NULL;
        OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &out);
        if (out != NULL) {
            CFRelease(out);
        }
        return (st == errSecSuccess) ? 1 : 0;
    }
}

int mk_unlock_clear_password(void) {
    @autoreleasepool {
        NSMutableDictionary *q = mk_keychain_base_query();
        OSStatus st = SecItemDelete((__bridge CFDictionaryRef)q);
        if (st == errSecSuccess || st == errSecItemNotFound) {
            return 0;
        }
        return (int)st;
    }
}

int mk_unlock_is_locked(void) {
    @autoreleasepool {
        CFDictionaryRef dict = CGSessionCopyCurrentDictionary();
        if (dict == NULL) {
            return 0;
        }
        int locked = 0;
        CFBooleanRef val = (CFBooleanRef)CFDictionaryGetValue(dict, CFSTR("CGSSessionScreenIsLocked"));
        if (val != NULL && CFGetTypeID(val) == CFBooleanGetTypeID()) {
            locked = CFBooleanGetValue(val) ? 1 : 0;
        }
        CFRelease(dict);
        return locked;
    }
}

static void mk_unlock_wake_display(void) {
    IOPMAssertionID aid = 0;
    if (IOPMAssertionDeclareUserActivity(CFSTR("MiniKVM AutoUnlock"), kIOPMUserActiveLocal, &aid) == kIOReturnSuccess) {
        usleep(80 * 1000);
        IOPMAssertionRelease(aid);
    }
}

// 将标准 US ANSI ASCII 字符映射为 macOS 真实硬件虚拟键码（kVK_ANSI_*）及 Shift 标记。
// macOS loginwindow 锁屏安全密码框常忽略 keyCode=0 的纯 Unicode 注入（甚至误当成 'a'），
// 使用真实硬件虚拟键码 + Shift 修饰位可大幅提升锁屏自动解锁稳定性。
static int mk_ascii_to_keycode(UniChar ch, CGKeyCode *outCode, int *outShift) {
    *outShift = 0;
    switch (ch) {
        case 'a': *outCode = 0x00; return 1;
        case 'b': *outCode = 0x0B; return 1;
        case 'c': *outCode = 0x08; return 1;
        case 'd': *outCode = 0x02; return 1;
        case 'e': *outCode = 0x0E; return 1;
        case 'f': *outCode = 0x03; return 1;
        case 'g': *outCode = 0x05; return 1;
        case 'h': *outCode = 0x04; return 1;
        case 'i': *outCode = 0x22; return 1;
        case 'j': *outCode = 0x26; return 1;
        case 'k': *outCode = 0x28; return 1;
        case 'l': *outCode = 0x25; return 1;
        case 'm': *outCode = 0x2E; return 1;
        case 'n': *outCode = 0x2D; return 1;
        case 'o': *outCode = 0x1F; return 1;
        case 'p': *outCode = 0x23; return 1;
        case 'q': *outCode = 0x0C; return 1;
        case 'r': *outCode = 0x0F; return 1;
        case 's': *outCode = 0x01; return 1;
        case 't': *outCode = 0x11; return 1;
        case 'u': *outCode = 0x20; return 1;
        case 'v': *outCode = 0x09; return 1;
        case 'w': *outCode = 0x0D; return 1;
        case 'x': *outCode = 0x07; return 1;
        case 'y': *outCode = 0x10; return 1;
        case 'z': *outCode = 0x06; return 1;

        case 'A': *outCode = 0x00; *outShift = 1; return 1;
        case 'B': *outCode = 0x0B; *outShift = 1; return 1;
        case 'C': *outCode = 0x08; *outShift = 1; return 1;
        case 'D': *outCode = 0x02; *outShift = 1; return 1;
        case 'E': *outCode = 0x0E; *outShift = 1; return 1;
        case 'F': *outCode = 0x03; *outShift = 1; return 1;
        case 'G': *outCode = 0x05; *outShift = 1; return 1;
        case 'H': *outCode = 0x04; *outShift = 1; return 1;
        case 'I': *outCode = 0x22; *outShift = 1; return 1;
        case 'J': *outCode = 0x26; *outShift = 1; return 1;
        case 'K': *outCode = 0x28; *outShift = 1; return 1;
        case 'L': *outCode = 0x25; *outShift = 1; return 1;
        case 'M': *outCode = 0x2E; *outShift = 1; return 1;
        case 'N': *outCode = 0x2D; *outShift = 1; return 1;
        case 'O': *outCode = 0x1F; *outShift = 1; return 1;
        case 'P': *outCode = 0x23; *outShift = 1; return 1;
        case 'Q': *outCode = 0x0C; *outShift = 1; return 1;
        case 'R': *outCode = 0x0F; *outShift = 1; return 1;
        case 'S': *outCode = 0x01; *outShift = 1; return 1;
        case 'T': *outCode = 0x11; *outShift = 1; return 1;
        case 'U': *outCode = 0x20; *outShift = 1; return 1;
        case 'V': *outCode = 0x09; *outShift = 1; return 1;
        case 'W': *outCode = 0x0D; *outShift = 1; return 1;
        case 'X': *outCode = 0x07; *outShift = 1; return 1;
        case 'Y': *outCode = 0x10; *outShift = 1; return 1;
        case 'Z': *outCode = 0x06; *outShift = 1; return 1;

        case '0': *outCode = 0x1D; return 1;
        case '1': *outCode = 0x12; return 1;
        case '2': *outCode = 0x13; return 1;
        case '3': *outCode = 0x14; return 1;
        case '4': *outCode = 0x15; return 1;
        case '5': *outCode = 0x17; return 1;
        case '6': *outCode = 0x16; return 1;
        case '7': *outCode = 0x1A; return 1;
        case '8': *outCode = 0x1C; return 1;
        case '9': *outCode = 0x19; return 1;

        case ' ':  *outCode = 0x31; return 1;
        case '-':  *outCode = 0x1B; return 1;
        case '=':  *outCode = 0x18; return 1;
        case '[':  *outCode = 0x21; return 1;
        case ']':  *outCode = 0x1E; return 1;
        case '\\': *outCode = 0x2A; return 1;
        case ';':  *outCode = 0x29; return 1;
        case '\'': *outCode = 0x27; return 1;
        case ',':  *outCode = 0x2B; return 1;
        case '.':  *outCode = 0x2F; return 1;
        case '/':  *outCode = 0x2C; return 1;
        case '`':  *outCode = 0x32; return 1;

        case '!': *outCode = 0x12; *outShift = 1; return 1;
        case '@': *outCode = 0x13; *outShift = 1; return 1;
        case '#': *outCode = 0x14; *outShift = 1; return 1;
        case '$': *outCode = 0x15; *outShift = 1; return 1;
        case '%': *outCode = 0x17; *outShift = 1; return 1;
        case '^': *outCode = 0x16; *outShift = 1; return 1;
        case '&': *outCode = 0x1A; *outShift = 1; return 1;
        case '*': *outCode = 0x1C; *outShift = 1; return 1;
        case '(': *outCode = 0x19; *outShift = 1; return 1;
        case ')': *outCode = 0x1D; *outShift = 1; return 1;
        case '_': *outCode = 0x1B; *outShift = 1; return 1;
        case '+': *outCode = 0x18; *outShift = 1; return 1;
        case '{': *outCode = 0x21; *outShift = 1; return 1;
        case '}': *outCode = 0x1E; *outShift = 1; return 1;
        case '|': *outCode = 0x2A; *outShift = 1; return 1;
        case ':': *outCode = 0x29; *outShift = 1; return 1;
        case '"': *outCode = 0x27; *outShift = 1; return 1;
        case '<': *outCode = 0x2B; *outShift = 1; return 1;
        case '>': *outCode = 0x2F; *outShift = 1; return 1;
        case '?': *outCode = 0x2C; *outShift = 1; return 1;
        case '~': *outCode = 0x32; *outShift = 1; return 1;
        default: return 0;
    }
}

static void mk_post_keycode(CGEventSourceRef src, CGKeyCode code, CGEventFlags flags) {
    CGEventRef down = CGEventCreateKeyboardEvent(src, code, true);
    if (down != NULL) {
        CGEventSetFlags(down, flags);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    usleep(18 * 1000);
    CGEventRef up = CGEventCreateKeyboardEvent(src, code, false);
    if (up != NULL) {
        CGEventSetFlags(up, flags);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

static void mk_post_shift_flag(CGEventSourceRef src, int down) {
    CGEventRef ev = CGEventCreateKeyboardEvent(src, (CGKeyCode)0x38, down ? true : false);
    if (ev != NULL) {
        CGEventSetType(ev, kCGEventFlagsChanged);
        CGEventSetFlags(ev, down ? kCGEventFlagMaskShift : 0);
        CGEventPost(kCGHIDEventTap, ev);
        CFRelease(ev);
    }
}

static void mk_post_password_char(CGEventSourceRef src, UniChar ch) {
    CGKeyCode code = 0;
    int needShift = 0;
    if (mk_ascii_to_keycode(ch, &code, &needShift)) {
        if (needShift) {
            mk_post_shift_flag(src, 1);
            usleep(10 * 1000);
            mk_post_keycode(src, code, kCGEventFlagMaskShift);
            usleep(10 * 1000);
            mk_post_shift_flag(src, 0);
        } else {
            mk_post_keycode(src, code, 0);
        }
        return;
    }
    // 非 ASCII 字符回退到 Unicode 字符串注入。
    CGEventRef down = CGEventCreateKeyboardEvent(src, 0, true);
    if (down != NULL) {
        CGEventKeyboardSetUnicodeString(down, 1, &ch);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
    }
    usleep(14 * 1000);
    CGEventRef up = CGEventCreateKeyboardEvent(src, 0, false);
    if (up != NULL) {
        CGEventKeyboardSetUnicodeString(up, 1, &ch);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
    }
}

static void mk_clear_password_field(CGEventSourceRef src) {
    // 发送 Cmd+A 后 Delete (0x33) 清空密码框残留字符，防止黑屏唤醒阶段误触导致密码错误。
    mk_post_keycode(src, (CGKeyCode)0x00, kCGEventFlagMaskCommand);
    usleep(25 * 1000);
    mk_post_keycode(src, (CGKeyCode)0x33, 0);
    usleep(40 * 1000);
}

static void mk_post_return_key(CGEventSourceRef src) {
    mk_post_keycode(src, (CGKeyCode)0x24, 0);
}

int mk_unlock_perform(void) {
    @autoreleasepool {
        if (!mk_unlock_is_locked()) {
            return 0;
        }
        if (!AXIsProcessTrusted()) {
            return 2;
        }

        // 从钥匙串安全读取本机登录密码。
        NSMutableDictionary *q = mk_keychain_base_query();
        q[(__bridge id)kSecReturnData] = @YES;
        q[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
        CFTypeRef dataRef = NULL;
        OSStatus st = SecItemCopyMatching((__bridge CFDictionaryRef)q, &dataRef);
        if (st != errSecSuccess || dataRef == NULL) {
            return 1;
        }
        NSData *pwdData = (NSData *)dataRef;
        NSString *pwdStr = [[NSString alloc] initWithData:pwdData encoding:NSUTF8StringEncoding];
        CFRelease(dataRef);
        if (pwdStr == nil || pwdStr.length == 0) {
            [pwdStr release];
            return 1;
        }

        // 唤醒黑屏显示器并等待 loginwindow 密码输入框就绪。
        mk_unlock_wake_display();
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (src != NULL) {
            CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
        }

        // 发一次无害微移鼠标 + Shift 修饰键唤醒屏保并激活密码输入框焦点。
        CGEventRef curEv = CGEventCreate(NULL);
        if (curEv != NULL) {
            CGPoint pt = CGEventGetLocation(curEv);
            CFRelease(curEv);
            CGEventRef mv1 = CGEventCreateMouseEvent(src, kCGEventMouseMoved, CGPointMake(pt.x + 2.0, pt.y), kCGMouseButtonLeft);
            if (mv1 != NULL) {
                CGEventPost(kCGHIDEventTap, mv1);
                CFRelease(mv1);
            }
            usleep(20 * 1000);
            CGEventRef mv2 = CGEventCreateMouseEvent(src, kCGEventMouseMoved, pt, kCGMouseButtonLeft);
            if (mv2 != NULL) {
                CGEventPost(kCGHIDEventTap, mv2);
                CFRelease(mv2);
            }
        }
        mk_post_shift_flag(src, 1);
        usleep(20 * 1000);
        mk_post_shift_flag(src, 0);

        // 等待外接显示器唤醒与密码框稳定（最多 1.1 秒），期间若用户已手动解锁则立刻退出。
        for (int i = 0; i < 22; i++) {
            usleep(50 * 1000);
            if (!mk_unlock_is_locked()) {
                [pwdStr release];
                if (src != NULL) CFRelease(src);
                return 0;
            }
        }

        NSUInteger len = pwdStr.length;
        UniChar *chars = (UniChar *)calloc(len, sizeof(UniChar));
        if (chars == NULL) {
            [pwdStr release];
            if (src != NULL) CFRelease(src);
            return -1;
        }
        [pwdStr getCharacters:chars range:NSMakeRange(0, len)];
        [pwdStr release];

        int unlocked = 0;
        // 最多尝试 2 次：首次若恰逢 Mac mini 外接显示器冷唤醒较慢，退避 800ms 清空后重试一次。
        for (int attempt = 0; attempt < 2 && !unlocked; attempt++) {
            if (attempt > 0) {
                usleep(800 * 1000);
                if (!mk_unlock_is_locked()) {
                    unlocked = 1;
                    break;
                }
            }

            mk_clear_password_field(src);
            for (NSUInteger i = 0; i < len; i++) {
                if (!mk_unlock_is_locked()) {
                    unlocked = 1;
                    break;
                }
                mk_post_password_char(src, chars[i]);
                usleep(30 * 1000);
            }
            if (unlocked) {
                break;
            }

            usleep(80 * 1000);
            if (mk_unlock_is_locked()) {
                mk_post_return_key(src);
            }

            // 轮询最多 3.0 秒确认解锁生效。
            for (int i = 0; i < 30; i++) {
                usleep(100 * 1000);
                if (!mk_unlock_is_locked()) {
                    unlocked = 1;
                    break;
                }
            }
        }

        memset_s(chars, len * sizeof(UniChar), 0, len * sizeof(UniChar));
        free(chars);
        if (src != NULL) {
            CFRelease(src);
        }

        return unlocked ? 0 : 3;
    }
}
