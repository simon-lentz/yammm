# Indented Fences

1-space indented fence:

 ```yammm
schema "one_space"
 ```

3-space indented fence:

   ```yammm
schema "three_space"
   ```

Zero-indent opening with 3-space indented closing:

```yammm
schema "valid_indent"

type IndentClose {
    id String primary
}
   ```
